package rules

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"
)

const (
	maxExprNodes    uint = 256
	maxMemoryBudget uint = 16384
	defaultEvalWait      = 200 * time.Millisecond
)

var safeBuiltins = []string{
	"len",
	"lower",
	"upper",
	"trim",
	"split",
	"join",
	"int",
	"float",
	"string",
	"abs",
	"min",
	"max",
	"now",
	"duration",
	"date",
	"get",
	"keys",
	"values",
	"count",
	"all",
	"any",
	"none",
	"one",
	"filter",
	"map",
	"hasPrefix",
	"hasSuffix",
	"contains",
}

// CompileBool compiles a rule expression inside a strict sandbox (node cap + safe builtins).
// Empty input defaults to constant true.
func CompileBool(source string) (*vm.Program, error) {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		trimmed = "true"
	}
	opts := []expr.Option{
		expr.Env(EvalEnv{}),
		expr.AsBool(),
		expr.MaxNodes(maxExprNodes),
		expr.WithContext("ctx"),
		expr.DisableAllBuiltins(),
	}
	for _, b := range safeBuiltins {
		opts = append(opts, expr.EnableBuiltin(b))
	}
	return expr.Compile(trimmed, opts...)
}

// EvalBool executes a compiled condition program with bounded memory and timeout.
func EvalBool(ctx context.Context, prog *vm.Program, env EvalEnv) (bool, error) {
	if prog == nil {
		return true, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	evalCtx, cancel := context.WithTimeout(ctx, defaultEvalWait)
	defer cancel()
	env.Ctx = evalCtx
	if env.Payload == nil {
		env.Payload = map[string]any{}
	}
	if env.NowUnix == 0 {
		env.NowUnix = time.Now().Unix()
	}
	machine := vm.VM{MemoryBudget: maxMemoryBudget}
	res, err := machine.Run(prog, env)
	if err != nil {
		return false, err
	}
	ok, valid := res.(bool)
	if !valid {
		return false, errors.New("规则表达式返回值必须为布尔类型")
	}
	return ok, nil
}
