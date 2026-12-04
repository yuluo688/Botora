package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"botora/internal/limits"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Check runs a local operator's exact module against one selected snapshot.
// The guest has no WASI, host modules, environment, stdout or filesystem.
type Check struct {
	InputSHA256  string `json:"input_sha256"`
	ModuleSHA256 string `json:"module_sha256"`
	Status       uint32 `json:"status"`
}

func CheckFile(ctx context.Context, dir, bot, modulePath, inputPath string) (Check, error) {
	return CheckFileWithLimit(ctx, dir, bot, modulePath, inputPath, limits.Default().WorkspacePatchMaxBytes)
}

func CheckFileWithLimit(ctx context.Context, dir, bot, modulePath, inputPath string, maxInputBytes int64) (Check, error) {
	if maxInputBytes <= 0 {
		maxInputBytes = limits.Default().WorkspacePatchMaxBytes
	}
	if !strings.HasSuffix(modulePath, ".wasm") {
		return Check{}, errors.New("检查模块必须是工作区内的 .wasm 文件")
	}
	module, err := readFile(dir, bot, modulePath, 128<<10)
	if err != nil {
		return Check{}, errors.New("无法读取检查模块（上限 128 KiB）")
	}
	input, err := readFile(dir, bot, inputPath, maxInputBytes)
	if err != nil {
		return Check{}, fmt.Errorf("无法读取指定检查文件（上限 %s）", limits.FormatBytes(maxInputBytes))
	}
	return runCheck(ctx, module, input)
}

func runCheck(ctx context.Context, module, input []byte) (Check, error) {
	res := Check{InputSHA256: fmt.Sprintf("%x", sha256.Sum256(input)), ModuleSHA256: fmt.Sprintf("%x", sha256.Sum256(module))}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cfg := wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(64).WithCloseOnContextDone(true).WithCoreFeatures(api.CoreFeaturesV1)
	r := wazero.NewRuntimeWithConfig(ctx, cfg)
	defer r.Close(context.Background())
	compiled, err := r.CompileModule(ctx, module)
	if err != nil {
		return res, errors.New("无法编译检查模块：格式不支持或超出 4 MiB 内存限制")
	}
	if len(compiled.ImportedFunctions()) != 0 || len(compiled.ImportedMemories()) != 0 {
		return res, errors.New("检查模块不得导入外部函数或内存")
	}
	// No host module is instantiated; any other kind of import is unresolved.
	guest, err := r.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithStartFunctions())
	if err != nil {
		return res, checkError(ctx, "无法加载检查模块（不允许任何外部导入）")
	}
	f := guest.ExportedFunction("check")
	mem := guest.ExportedMemory("memory")
	if f == nil || mem == nil {
		return res, errors.New("检查模块必须导出 memory 和 check(i32, i32) -> i32")
	}
	args, returns := f.Definition().ParamTypes(), f.Definition().ResultTypes()
	if len(args) != 2 || args[0] != api.ValueTypeI32 || args[1] != api.ValueTypeI32 || len(returns) != 1 || returns[0] != api.ValueTypeI32 {
		return res, errors.New("check 签名必须是 (i32, i32) -> i32")
	}
	// Place the file in fresh page(s), without clobbering initial guest data.
	pages := uint32((len(input) + 65535) / 65536)
	if pages == 0 {
		pages = 1
	}
	page, ok := mem.Grow(pages)
	if !ok || !mem.Write(page<<16, input) {
		return res, errors.New("检查模块未给输入预留可增长的内存")
	}
	ret, err := f.Call(ctx, uint64(page)<<16, uint64(len(input)))
	if err != nil {
		return res, checkError(ctx, "检查模块异常退出，未获得可确认的结果")
	}
	res.Status = uint32(ret[0])
	return res, nil
}

func checkError(ctx context.Context, fallback string) error {
	if ctx.Err() != nil {
		return errors.New("检查已取消或超过 2 秒预算")
	}
	return errors.New(fallback)
}
