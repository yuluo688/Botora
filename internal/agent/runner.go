package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"botora/internal/bus"
	"botora/internal/hooks"
	"botora/internal/tools"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// ErrExceedMaxIterations is returned when the native tool loop exhausts its iteration cap.
var ErrExceedMaxIterations = errors.New("exceeded max iterations")

const (
	defaultPrompt     = "你是一个务实高效的自主智能助手。如果需要查询或操作当前环境，请直接调用可用工具核对事实，然后给出准确简洁的结论；切勿编造工具未返回的信息。"
	defaultLoopSteps  = 24
	maxLoopRepeatWarn = 4
)

type stepTextKey struct{}

func WithStepTextCallback(ctx context.Context, fn func(string)) context.Context {
	if ctx == nil || fn == nil {
		return ctx
	}
	return context.WithValue(ctx, stepTextKey{}, fn)
}

func stepTextCallbackFromContext(ctx context.Context) func(string) {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(stepTextKey{}).(func(string))
	return fn
}

// Tool adapts a simple JSON-in/JSON-out callback to an Eino invokable tool.
type Tool struct {
	Name, Description string
	Params            map[string]*schema.ParameterInfo
	Run               func(context.Context, string) (string, error)
}

func (t Tool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: t.Name, Desc: t.Description, ParamsOneOf: schema.NewParamsOneOfByParams(t.Params)}, nil
}

func (t Tool) InvokableRun(ctx context.Context, in string, _ ...tool.Option) (string, error) {
	return t.Run(ctx, in)
}

// Execute runs a bounded single-turn native Go tool loop with default instructions.
func Execute(ctx context.Context, m model.ToolCallingChatModel, toolSet []tool.BaseTool, goal string, iterations int) (string, error) {
	return execute(ctx, m, toolSet, []*schema.Message{schema.UserMessage(goal)}, iterations, defaultPrompt)
}

func execute(ctx context.Context, m model.ToolCallingChatModel, toolSet []tool.BaseTool, messages []*schema.Message, iterations int, instruction string, opts ...LoopOption) (string, error) {
	return executeSegment(ctx, m, toolSet, messages, iterations, instruction, nil, opts...)
}

func executeSegment(
	ctx context.Context,
	m model.ToolCallingChatModel,
	toolSet []tool.BaseTool,
	messages []*schema.Message,
	iterations int,
	instruction string,
	progress *AssistantProgress,
	opts ...LoopOption,
) (string, error) {
	if m == nil {
		return "", errors.New("未配置对话模型")
	}
	if iterations <= 0 {
		iterations = defaultLoopSteps
	}
	cfg := loopConfigFromContext(ctx, opts...)
	emitLive := liveOutputCallbackFromContext(ctx)
	stepText := stepTextCallbackFromContext(ctx)

	if emitLive != nil {
		cfg.middlewares = append(cfg.middlewares, LiveToolMiddleware(emitLive))
	}

	// Build single immutable leading System message (KV-cache friendly, never template-expanded).
	work := make([]*schema.Message, 0, len(messages)+2)
	if strings.TrimSpace(instruction) != "" {
		work = append(work, schema.SystemMessage(instruction))
	}
	for _, msg := range messages {
		if msg != nil {
			work = append(work, cloneMessage(msg))
		}
	}

	var boundModel model.ToolCallingChatModel = m
	var boundSignature string
	activeTools := slices.Clone(toolSet)
	toolIndex, sig, err := indexToolSet(ctx, activeTools)
	if err != nil {
		return "", err
	}
	if len(toolIndex.infos) > 0 {
		bm, err := m.WithTools(toolIndex.infos)
		if err != nil {
			return "", err
		}
		boundModel = bm
	}
	boundSignature = sig

	repeatTracker := &toolLoopGuard{}

	for step := 0; step < iterations; step++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		// Allow live extension/discovery tool surface refreshes cleanly between turns.
		if cfg.toolProvider != nil {
			nextTools := cfg.toolProvider(ctx, activeTools)
			nextIndex, nextSig, err := indexToolSet(ctx, nextTools)
			if err == nil && nextSig != boundSignature {
				if len(nextIndex.infos) > 0 {
					if bm, err := m.WithTools(nextIndex.infos); err == nil {
						boundModel = bm
						activeTools = nextTools
						toolIndex = nextIndex
						boundSignature = nextSig
					}
				} else {
					boundModel = m
					activeTools = nextTools
					toolIndex = nextIndex
					boundSignature = nextSig
				}
			}
		}

		// Apply cache-preserving compaction & delayed image pruning before each model request.
		modelMsgs := prepareModelMessages(ctx, cfg.archiveDB, cfg.conversationID, cfg.contextBudget, work)

		// On final allowed step with accumulated exchanges, synthesize cleanly if needed.
		callModel := boundModel
		promptChars := estimateMessagesChars(modelMsgs)
		if cfg.hooksReg != nil {
			if err := cfg.hooksReg.RunBeforeLLM(ctx, &hooks.LLMBeforeInput{
				TaskID:       cfg.taskID,
				BotID:        cfg.botID,
				MessageCount: len(modelMsgs),
				ToolCount:    len(toolIndex.infos),
				PromptChars:  promptChars,
			}); err != nil {
				return "", err
			}
		}

		llmStart := time.Now()
		assistantMsg, streamedText, err := invokeModelStep(ctx, callModel, modelMsgs, emitLive, step > 0)
		llmDur := time.Since(llmStart)
		if cfg.hooksReg != nil {
			var inTok, outTok, cachedTok int64
			var finishReason string
			if assistantMsg != nil && assistantMsg.ResponseMeta != nil {
				finishReason = assistantMsg.ResponseMeta.FinishReason
				if assistantMsg.ResponseMeta.Usage != nil {
					inTok = int64(assistantMsg.ResponseMeta.Usage.PromptTokens)
					outTok = int64(assistantMsg.ResponseMeta.Usage.CompletionTokens)
					cachedTok = int64(assistantMsg.ResponseMeta.Usage.PromptTokenDetails.CachedTokens)
				}
			}
			cfg.hooksReg.RunAfterLLM(ctx, &hooks.LLMAfterInput{
				TaskID:       cfg.taskID,
				BotID:        cfg.botID,
				FinishReason: finishReason,
				InputTokens:  inTok,
				OutputTokens: outTok,
				CachedTokens: cachedTok,
				Err:          err,
				Duration:     llmDur,
			})
		}
		if err != nil {
			return "", err
		}
		if assistantMsg == nil {
			return "", errors.New("模型未返回有效回复")
		}

		// Scrub internal `<memory-context>` tags cleanly.
		assistantMsg.Content = StripMemoryContextTags(assistantMsg.Content)

		// Done when model produced final text/reply with no pending tool calls.
		if len(assistantMsg.ToolCalls) == 0 {
			finalText := strings.TrimSpace(assistantMsg.Content)
			if emitLive != nil && !streamedText && finalText != "" {
				emitLive(LiveOutput{Text: finalText})
			}
			if os.Getenv("BOTORA_TRACE_TURNS") != "" {
				fmt.Fprintf(os.Stderr, "[BOTORA] completed steps=%d final_len=%d\n", step+1, len(finalText))
			}
			return finalText, nil
		}

		// Model requested tools -> optionally forward any reasoning prose via stepText before tool run,
		// except when report_task_progress itself reports status this turn.
		hasProgressReport := false
		for _, tc := range assistantMsg.ToolCalls {
			if tc.Function.Name == "report_task_progress" {
				hasProgressReport = true
				break
			}
		}
		if stepText != nil && !hasProgressReport && strings.TrimSpace(assistantMsg.Content) != "" {
			stepText(strings.TrimSpace(assistantMsg.Content))
		}

		// Execute tool calls cleanly (parallel batches for read-only tools, serialized for mutating tools).
		toolMsgs, repeatErr := runToolCallBatch(ctx, assistantMsg.ToolCalls, toolIndex.invokables, cfg, repeatTracker)
		if repeatErr != nil {
			return "", repeatErr
		}

		// Persist complete exchange into working context AND AssistantProgress atomically.
		assistantCopy := cloneMessage(assistantMsg)
		work = append(work, assistantCopy)
		work = append(work, toolMsgs...)
		if progress != nil {
			progress.exchanges = append(progress.exchanges, assistantCopy)
			progress.exchanges = append(progress.exchanges, toolMsgs...)
		}

		// Poll steering queue cleanly so mid-turn user directives steer the next step immediately.
		if cfg.steeringFn != nil {
			if dirs := cfg.steeringFn(); len(dirs) > 0 {
				var sb strings.Builder
				sb.WriteString("<steering>\n")
				for _, d := range dirs {
					sb.WriteString("- ")
					sb.WriteString(d)
					sb.WriteByte('\n')
				}
				sb.WriteString("</steering>")
				steerMsg := schema.UserMessage(sb.String())
				work = append(work, steerMsg)
				if progress != nil {
					progress.exchanges = append(progress.exchanges, steerMsg)
				}
			}
		}
	}

	return "", ErrExceedMaxIterations
}

func invokeModelStep(
	ctx context.Context,
	m model.ToolCallingChatModel,
	msgs []*schema.Message,
	emitLive func(LiveOutput),
	hasPriorSteps bool,
) (*schema.Message, bool, error) {
	if emitLive == nil {
		msg, err := m.Generate(ctx, msgs)
		return msg, false, err
	}

	if hasPriorSteps {
		emitLive(LiveOutput{Reset: true})
	}
	sr, err := m.Stream(ctx, msgs)
	if err != nil {
		return nil, false, err
	}
	defer sr.Close()

	var scrubber streamTagScrubber
	var chunks []*schema.Message
	streamedAny := false
	for {
		chunk, err := sr.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, streamedAny, err
		}
		if chunk == nil {
			continue
		}
		chunks = append(chunks, chunk)
		if chunk.Content != "" && len(chunk.ToolCalls) == 0 {
			if clean := scrubber.Push(chunk.Content); clean != "" {
				streamedAny = true
				emitLive(LiveOutput{Text: clean})
			}
		}
	}
	if tail := scrubber.Flush(); tail != "" {
		streamedAny = true
		emitLive(LiveOutput{Text: tail})
	}
	if len(chunks) == 0 {
		return schema.AssistantMessage("", nil), streamedAny, nil
	}
	return mergeStreamChunks(chunks), streamedAny, nil
}

func mergeStreamChunks(chunks []*schema.Message) *schema.Message {
	if len(chunks) == 1 {
		out := cloneMessage(chunks[0])
		if out.Role == "" {
			out.Role = schema.Assistant
		}
		return out
	}
	// Try concatenating only if role/tool indices are uniform, otherwise manually reconstruct tool calls safely
	// (avoids schema.ConcatMessages dropping ToolCalls when mock/streaming chunks omit ToolCall.Index).
	hasNilToolIndex := false
	for _, c := range chunks {
		for _, tc := range c.ToolCalls {
			if tc.Index == nil {
				hasNilToolIndex = true
				break
			}
		}
	}
	if !hasNilToolIndex {
		if merged, err := schema.ConcatMessages(chunks); err == nil && merged != nil {
			if merged.Role == "" {
				merged.Role = schema.Assistant
			}
			return merged
		}
	}
	out := schema.AssistantMessage("", nil)
	type callAccum struct {
		call schema.ToolCall
		args strings.Builder
	}
	var calls []*callAccum
	byIdx := make(map[int]*callAccum)
	byID := make(map[string]*callAccum)
	for _, c := range chunks {
		if c == nil {
			continue
		}
		out.Content += c.Content
		out.ReasoningContent += c.ReasoningContent
		if c.ResponseMeta != nil {
			out.ResponseMeta = c.ResponseMeta
		}
		for _, tc := range c.ToolCalls {
			var acc *callAccum
			if tc.Index != nil {
				acc = byIdx[*tc.Index]
				if acc == nil {
					acc = &callAccum{call: tc}
					byIdx[*tc.Index] = acc
					calls = append(calls, acc)
				}
			} else if tc.ID != "" {
				acc = byID[tc.ID]
				if acc == nil {
					acc = &callAccum{call: tc}
					byID[tc.ID] = acc
					calls = append(calls, acc)
				}
			} else if len(calls) > 0 {
				acc = calls[len(calls)-1]
			} else {
				acc = &callAccum{call: tc}
				calls = append(calls, acc)
			}
			if tc.ID != "" {
				acc.call.ID = tc.ID
			}
			if tc.Type != "" {
				acc.call.Type = tc.Type
			}
			if tc.Function.Name != "" {
				acc.call.Function.Name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				acc.args.WriteString(tc.Function.Arguments)
			}
		}
	}
	if len(calls) > 0 {
		out.ToolCalls = make([]schema.ToolCall, len(calls))
		for i, acc := range calls {
			acc.call.Function.Arguments = acc.args.String()
			out.ToolCalls[i] = acc.call
		}
	}
	return out
}

type indexedTools struct {
	infos      []*schema.ToolInfo
	invokables map[string]tool.InvokableTool
}

func indexToolSet(ctx context.Context, list []tool.BaseTool) (indexedTools, string, error) {
	res := indexedTools{
		infos:      make([]*schema.ToolInfo, 0, len(list)),
		invokables: make(map[string]tool.InvokableTool, len(list)),
	}
	var names strings.Builder
	for _, bt := range list {
		if bt == nil {
			continue
		}
		info, err := bt.Info(ctx)
		if err != nil {
			return res, "", err
		}
		inv, ok := bt.(tool.InvokableTool)
		if !ok {
			continue
		}
		res.infos = append(res.infos, info)
		res.invokables[info.Name] = inv
		names.WriteString(info.Name)
		names.WriteByte('|')
	}
	return res, names.String(), nil
}

type toolLoopGuard struct {
	lastCallKey   string
	lastResultKey string
	streak        int
}

func (g *toolLoopGuard) record(calls []schema.ToolCall, results []*schema.Message) bool {
	if len(calls) == 0 {
		g.lastCallKey = ""
		g.lastResultKey = ""
		g.streak = 0
		return false
	}
	var cb, rb strings.Builder
	for i, c := range calls {
		cb.WriteString(c.Function.Name)
		cb.WriteByte('=')
		cb.WriteString(strings.TrimSpace(c.Function.Arguments))
		cb.WriteByte(';')
		if i < len(results) && results[i] != nil {
			rb.WriteString(results[i].Content)
			rb.WriteByte(';')
		}
	}
	ck, rk := cb.String(), rb.String()
	if ck == g.lastCallKey && rk == g.lastResultKey {
		g.streak++
	} else {
		g.lastCallKey = ck
		g.lastResultKey = rk
		g.streak = 1
	}
	return g.streak >= maxLoopRepeatWarn
}

func runToolCallBatch(
	ctx context.Context,
	calls []schema.ToolCall,
	invokables map[string]tool.InvokableTool,
	cfg loopConfig,
	guard *toolLoopGuard,
) ([]*schema.Message, error) {
	results := make([]*schema.Message, len(calls))

	isReadOnly := func(name string) bool {
		if cfg.readOnlyFn != nil {
			return cfg.readOnlyFn(name)
		}
		return tools.HeuristicReadOnly(name)
	}

	execOne := func(idx int, c schema.ToolCall) error {
		inv := invokables[c.Function.Name]
		if inv == nil && cfg.toolLookup != nil {
			if bt, ok := cfg.toolLookup(c.Function.Name); ok {
				if fallbackInv, ok := bt.(tool.InvokableTool); ok {
					inv = fallbackInv
				}
			}
		}
		msg, err := executeSingleToolCall(ctx, c, inv, cfg, isReadOnly(c.Function.Name))
		if err != nil {
			return err
		}
		results[idx] = msg
		return nil
	}

	// Execute contiguous spans: read-only runs up to maxParallelReads concurrently;
	// mutating calls flush pending reads first and execute sequentially.
	for i := 0; i < len(calls); {
		if !isReadOnly(calls[i].Function.Name) {
			if err := execOne(i, calls[i]); err != nil {
				return nil, err
			}
			i++
			continue
		}
		j := i
		for j < len(calls) && isReadOnly(calls[j].Function.Name) {
			j++
		}
		if j-i == 1 {
			if err := execOne(i, calls[i]); err != nil {
				return nil, err
			}
			i = j
			continue
		}
		sem := make(chan struct{}, cfg.maxParallelReads)
		var wg sync.WaitGroup
		var firstErr error
		var errMu sync.Mutex
		for k := i; k < j; k++ {
			idx := k
			call := calls[k]
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if err := execOne(idx, call); err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
		i = j
	}
	if guard != nil && guard.record(calls, results) && len(results) > 0 && results[len(results)-1] != nil {
		last := results[len(results)-1]
		last.Content += "\n[系统提示：检测到相同参数与返回结果已连续重复，请基于已有结果调整步骤或直接总结回复。]"
	}
	return results, nil
}

func executeSingleToolCall(
	ctx context.Context,
	call schema.ToolCall,
	inv tool.InvokableTool,
	cfg loopConfig,
	readOnly bool,
) (*schema.Message, error) {
	toolName := call.Function.Name
	argsJSON := call.Function.Arguments
	if inv == nil {
		return schema.ToolMessage(fmt.Sprintf(`{"error":"未知工具 %s"}`, toolName), call.ID, schema.WithToolName(toolName)), nil
	}

	var argsMap map[string]any
	_ = json.Unmarshal([]byte(argsJSON), &argsMap)

	// Hook: BeforeTool interceptors.
	if cfg.hooksReg != nil {
		dec, err := cfg.hooksReg.RunBeforeTool(ctx, &hooks.ToolBeforeInput{
			TaskID:     cfg.taskID,
			BotID:      cfg.botID,
			ToolName:   toolName,
			ReadOnly:   readOnly,
			Args:       argsMap,
			TrustLevel: cfg.trustLevel,
		})
		if err != nil {
			return nil, err
		}
		if dec.Action == hooks.ActionDeny || dec.Action == hooks.ActionRequireApproval {
			reason := strings.TrimSpace(dec.Reason)
			if reason == "" {
				reason = "工具调用被策略 Hook 拒绝"
			}
			return schema.ToolMessage(fmt.Sprintf(`{"error":%q}`, reason), call.ID, schema.WithToolName(toolName)), nil
		}
		if len(dec.ArgsOverride) > 0 {
			if raw, merr := json.Marshal(dec.ArgsOverride); merr == nil {
				argsJSON = string(raw)
			}
		}
	}

	if cfg.eventBus != nil {
		cfg.eventBus.Publish(bus.Event{
			Topic:   bus.TopicToolBefore,
			BotID:   cfg.botID,
			TaskID:  cfg.taskID,
			Payload: map[string]any{"tool": toolName, "read_only": readOnly},
		})
	}

	endpoint := ToolEndpoint(func(c context.Context, a string) (string, error) {
		return inv.InvokableRun(c, a)
	})
	for i := len(cfg.middlewares) - 1; i >= 0; i-- {
		mw := cfg.middlewares[i]
		next := endpoint
		endpoint = func(c context.Context, a string) (string, error) {
			return mw(c, toolName, a, next)
		}
	}

	start := time.Now()
	out, err := endpoint(ctx, argsJSON)
	dur := time.Since(start)

	if cfg.hooksReg != nil {
		if hooked, herr := cfg.hooksReg.RunAfterTool(ctx, &hooks.ToolAfterInput{
			TaskID:   cfg.taskID,
			BotID:    cfg.botID,
			ToolName: toolName,
			Args:     argsMap,
			Result:   out,
			Err:      err,
			Duration: dur,
		}); herr == nil && err == nil {
			out = hooked
		}
	}

	if cfg.eventBus != nil {
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		cfg.eventBus.Publish(bus.Event{
			Topic:  bus.TopicToolAfter,
			BotID:  cfg.botID,
			TaskID: cfg.taskID,
			Payload: map[string]any{
				"tool":        toolName,
				"read_only":   readOnly,
				"duration_ms": dur.Milliseconds(),
				"error":       errText,
			},
		})
	}

	if err != nil {
		return nil, err
	}

	// Archival bounded truncation prevents huge tool outputs from saturating context.
	out = tools.ArchiveToolOutput(ctx, cfg.archiveDB, cfg.taskID, cfg.conversationID, toolName, out, cfg.maxToolOutputBytes)
	return schema.ToolMessage(out, call.ID, schema.WithToolName(toolName)), nil
}
