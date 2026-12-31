// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"cmp"
	"context"
	stdErr "errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/binaek/perch"
	"github.com/sentrie-sh/sentrie/ast"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/capabilities"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/runtime/js"
	"github.com/sentrie-sh/sentrie/runtime/trace"
	"github.com/sentrie-sh/sentrie/trinary"
	"github.com/sentrie-sh/sentrie/xerr"
)

type NewExecutorOption func(*executorImpl)

const (
	// DefaultEvalTimeout bounds one ExecRule or ExecPolicy call unless
	// overridden with WithEvalTimeout (#142). When it passes while a module call
	// or load is running, that JavaScript is interrupted and the evaluation fails
	// with context.DeadlineExceeded. Sentrie's own expression evaluation does not
	// check it (#225).
	DefaultEvalTimeout = 10 * time.Second

	// defaultCallMemoizeCacheEntries bounds the call memoization cache unless
	// overridden with WithCallMemoizeCacheSize.
	defaultCallMemoizeCacheEntries = 10_000
)

// WithEvalTimeout sets the deadline for each ExecRule or ExecPolicy call.
// A value <= 0 disables the executor's own deadline; the caller's context
// still applies.
func WithEvalTimeout(d time.Duration) NewExecutorOption {
	return func(e *executorImpl) {
		e.evalTimeout = d
	}
}

// evalTimeoutKey carries a per-evaluation deadline set by ContextWithEvalTimeout.
type evalTimeoutKey struct{}

// ContextWithEvalTimeout returns a context under which ExecRule and ExecPolicy
// use d as their deadline instead of the executor's WithEvalTimeout value
// (#243). It replaces the executor's deadline rather than adding a second one,
// so a timeout still reports "evaluation exceeded its <d> deadline". d may be
// longer than the executor's value, so the caller is responsible for capping
// it; serve's API clamps it to --eval-max-timeout. A value <= 0 is ignored.
func ContextWithEvalTimeout(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, evalTimeoutKey{}, d)
}

// WithCallMemoizeCacheSize sets the maximum number of entries in the call memoization cache.
func WithCallMemoizeCacheSize(entries int) NewExecutorOption {
	return func(e *executorImpl) {
		e.callMemoizePerch = perch.New[any](entries)
	}
}

type ExecutorOutput struct {
	PolicyName  string              `json:"policy"`
	Namespace   string              `json:"namespace"`
	RuleName    string              `json:"rule"`
	Decision    *Decision           `json:"decision"`
	Attachments DecisionAttachments `json:"attachments"`
	RuleNode    *trace.Node         `json:"trace"`
	// Error is set when this rule failed (#143); the decision is then unknown.
	// It is omitted from JSON for a rule that succeeded.
	Error *RuleError `json:"error,omitempty"`
}

func (e *ExecutorOutput) ToTrinary() trinary.Value {
	return e.Decision.State
}

type Executor interface {
	ExecPolicy(ctx context.Context, namespace, policy string, facts map[string]any) ([]*ExecutorOutput, error)
	ExecRule(ctx context.Context, namespace, policy, rule string, facts map[string]any) (*ExecutorOutput, error)
	Index() *index.Index
	// BuiltinModules lists the registered built-in modules, sorted, for health checks.
	BuiltinModules() []string
	// Data is where values for the pack's data declarations are delivered and
	// their state is read.
	Data() *DataStore
	// Close releases every loaded module. Evaluations started afterwards fail
	// with ErrExecutorClosed once they need a module. Close is idempotent.
	Close() error
}

// ErrExecutorClosed is returned when an evaluation needs a module after Close.
var ErrExecutorClosed = stdErr.New("executor is closed")

// ErrCallableDecision is the error of a rule whose whole value is a callable
// (#141). A lambda is not a decision: there is nothing to report, so the rule
// fails rather than encoding a placeholder. A callable nested inside a rule's
// value is fine and encodes as {"kind":"callable"} (see box.Value.MarshalJSON).
var ErrCallableDecision = stdErr.New("a rule's value cannot be a callable")

// moduleLoad is one module's entry in the executor's lifetime module map. done
// is closed once module and err are set, so concurrent first users wait on a
// single load (singleflight) rather than each loading the module.
type moduleLoad struct {
	done   chan struct{}
	module *jsModule
	err    error
}

// executorImpl ties together the index, JS loader, and evaluation.
type executorImpl struct {
	index            *index.Index
	jsRegistry       *js.Registry
	callMemoizePerch *perch.Perch[any]
	evalTimeout      time.Duration
	capabilities     *capabilities.Capabilities // operator grant; nil allows everything (WithCapabilities)

	// data holds the current value of every data declaration.
	data *DataStore

	// modules holds every loaded module for the executor's lifetime, keyed by
	// module path. Its size is bounded by the pack's distinct `use` targets, so
	// it needs no eviction (#191).
	modulesMu     sync.Mutex
	modules       map[string]*moduleLoad
	modulesClosed bool
	// moduleLoads counts module loads started, for tests and diagnostics.
	moduleLoads atomic.Int64
}

// NewExecutor builds an Executor with built-in @sentrie/* modules registered.
func NewExecutor(idx *index.Index, opts ...NewExecutorOption) (Executor, error) {
	exec := &executorImpl{
		index:            idx,
		jsRegistry:       js.NewRegistry(idx.Pack.Location),
		callMemoizePerch: perch.New[any](defaultCallMemoizeCacheEntries),
		evalTimeout:      DefaultEvalTimeout,
		modules:          map[string]*moduleLoad{},
	}

	exec.jsRegistry.RegisterGoBuiltin("uuid", js.BuiltinUuidGo)
	exec.jsRegistry.RegisterGoBuiltin("crypto", js.BuiltinCryptoGo)
	exec.jsRegistry.RegisterGoBuiltin("time", js.BuiltinTimeGo)
	exec.jsRegistry.RegisterGoBuiltin("encoding", js.BuiltinEncodingGo)
	exec.jsRegistry.RegisterGoBuiltin("collection", js.BuiltinCollectionGo)
	exec.jsRegistry.RegisterGoBuiltin("jwt", js.BuiltinJwtGo)
	exec.jsRegistry.RegisterGoBuiltin("regex", js.BuiltinRegexGo)
	exec.jsRegistry.RegisterGoBuiltin("net", js.BuiltinNetGo)
	exec.jsRegistry.RegisterGoBuiltin("hash", js.BuiltinHashGo)
	exec.jsRegistry.RegisterGoBuiltin("url", js.BuiltinUrlGo)
	exec.jsRegistry.RegisterGoBuiltin("string", js.BuiltinStringGo)
	exec.jsRegistry.RegisterGoBuiltin("json", js.BuiltinJsonGo)
	exec.jsRegistry.RegisterGoBuiltin("semver", js.BuiltinSemverGo)
	exec.jsRegistry.RegisterGoBuiltin("math", js.BuiltinMathGo)

	// Register TypeScript builtin module for JavaScript globals
	exec.jsRegistry.RegisterTSBuiltin("js", string(js.BuiltinJSTS))

	exec.data = &DataStore{exec: exec}

	for _, opt := range opts {
		opt(exec)
	}

	// Each bundled default is checked against its declared type once, here, so
	// a pack whose data does not match fails before serving a request.
	// The check is CPU-only over data already in memory; NewExecutor has no
	// caller context to bound it with.
	if err := exec.data.loadDefaults(context.Background()); err != nil {
		return nil, err
	}

	return exec, nil
}

func (e *executorImpl) Index() *index.Index {
	return e.index
}

func (e *executorImpl) Data() *DataStore {
	return e.data
}

func (e *executorImpl) BuiltinModules() []string {
	return e.jsRegistry.BuiltinModules()
}

// Close drops every loaded module and rejects later module loads. A module call
// already running keeps its own VM and finishes normally; nothing it holds is
// shared with the modules being dropped.
func (e *executorImpl) Close() error {
	// Collect under modulesMu, close after releasing it, so a module stuck in
	// its own code can never hold up every other module load.
	e.modulesMu.Lock()
	if e.modulesClosed {
		e.modulesMu.Unlock()
		return nil
	}
	e.modulesClosed = true
	var loaded []*jsModule
	for _, l := range e.modules {
		select {
		case <-l.done:
			if l.module != nil {
				loaded = append(loaded, l.module)
			}
		default:
			// Still loading: the loader sees modulesClosed and closes it.
		}
	}
	e.modules = nil
	e.modulesMu.Unlock()

	for _, m := range loaded {
		m.close()
	}
	return nil
}

// withEvalDeadline derives the per-evaluation deadline from ctx. The returned
// cancel releases it. annotate says so in an error when this deadline (not the
// caller's) is what ended the evaluation; ExecPolicy applies it to each rule's
// error. A nested ExecRule (a cross-policy import) inherits whichever deadline
// is earlier. A deadline set with ContextWithEvalTimeout takes the place of
// the executor's own.
func (e *executorImpl) withEvalDeadline(parent context.Context) (_ context.Context, cancel func(), annotate func(error) error) {
	timeout := e.evalTimeout
	if d, ok := parent.Value(evalTimeoutKey{}).(time.Duration); ok && d > 0 {
		timeout = d
	}
	if timeout <= 0 {
		return parent, func() {}, func(err error) error { return err }
	}
	ctx, cancelCtx := context.WithTimeout(parent, timeout)
	return ctx, cancelCtx, func(err error) error {
		if err != nil && parent.Err() == nil && stdErr.Is(ctx.Err(), context.DeadlineExceeded) && stdErr.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("evaluation exceeded its %s deadline: %w", timeout, err)
		}
		return err
	}
}

// ExecPolicy executes every exported rule concurrently and returns one output
// per rule, in no particular order (#143). A rule that fails does not stop the
// others: its output reports unknown and carries the failure in Error. When any
// rule failed the returned error is a RuleErrors holding those failures, so a
// caller that wants the partial results checks for it with errors.As. Any other
// error, with nil outputs, is a request error: the policy did not resolve, or
// its facts did not bind or validate (a missing required fact, say).
func (e *executorImpl) ExecPolicy(ctx context.Context, namespace, policy string, facts map[string]any) ([]*ExecutorOutput, error) {
	ctx, cancel, annotate := e.withEvalDeadline(ctx)
	defer cancel()
	// One pin for every rule, so they cannot answer from different data.
	ctx = e.data.withDataPin(ctx)

	p, err := e.index.ResolvePolicy(namespace, policy)
	if err != nil {
		return nil, err
	}

	// Each goroutine builds its own output and touches the shared slices only
	// under theLock, with one append per rule, panic or not.
	theLock := &sync.Mutex{}
	var ruleErrs RuleErrors
	reqErrs := map[string]error{} // rule name -> its request error
	outputs := make([]*ExecutorOutput, 0, len(p.RuleExports))
	wg := &sync.WaitGroup{}
	for exportedName, ruleExport := range p.RuleExports {
		ruleName := exportedName
		if ruleExport != nil && ruleExport.RuleName != "" {
			ruleName = ruleExport.RuleName
		}
		wg.Go(func() {
			report := func(output *ExecutorOutput, err error) {
				output = e.markDevCapabilities(withRuleError(output, namespace, policy, ruleName, annotate(err)))
				theLock.Lock()
				defer theLock.Unlock()
				if output.Error != nil {
					ruleErrs = append(ruleErrs, output.Error)
					if reqErr := (*requestError)(nil); stdErr.As(output.Error, &reqErr) {
						reqErrs[ruleName] = output.Error.err
					}
				}
				outputs = append(outputs, output)
			}
			defer func() {
				if r := recover(); r != nil {
					report(nil, fmt.Errorf("panic in ExecRule %q: %v", ruleName, r))
				}
			}()

			report(e.execRuleFrom(ctx, namespace, policy, ruleName, facts, nil))
		})
	}
	wg.Wait()

	// Facts are the policy's, so a fact error is the same for every rule and
	// is the request's error (#143). Rules importing other policies can hit
	// different fact errors (#147), so the earliest declared rule's is
	// returned, whatever order the rules finished in.
	if len(reqErrs) > 0 {
		return nil, firstDeclaredError(p, reqErrs)
	}
	if len(ruleErrs) > 0 {
		return outputs, ruleErrs
	}
	return outputs, nil
}

// ExecRule executes an exported rule and returns the result. On failure it
// still returns an output, reporting unknown with the failure in Error, next
// to the error itself (#143).
func (e *executorImpl) ExecRule(ctx context.Context, namespace, policy, rule string, injectedFacts map[string]any) (*ExecutorOutput, error) {
	output, err := e.execRuleFrom(ctx, namespace, policy, rule, injectedFacts, nil)
	return e.markDevCapabilities(withRuleError(output, namespace, policy, rule, err)), err
}

// markDevCapabilities marks the trace of a reported decision made under
// --dev-capabilities, so that it cannot pass for one made under a real grant
// (#339). A rule that failed before it began evaluating has no trace, and gets
// a root node that carries the mark and the rule's error.
func (e *executorImpl) markDevCapabilities(output *ExecutorOutput) *ExecutorOutput {
	if e.capabilities == nil || !e.capabilities.Unrestricted {
		return output
	}
	if output.RuleNode == nil {
		output.RuleNode = &trace.Node{Kind: "rule_statement", Op: "rule-outcome", Meta: map[string]any{
			"namespace": output.Namespace,
			"policy":    output.PolicyName,
			"rule":      output.RuleName,
		}}
		if output.Error != nil {
			output.RuleNode.SetErr(output.Error)
		}
	}
	output.RuleNode.Meta["dev_capabilities"] = true
	return output
}

// execRuleFrom is ExecRule for a rule evaluated on behalf of caller, an
// importing rule's context (nil for a top-level evaluation). The new root
// context takes over the caller's call depth and eval frame counter, so an
// imported decision does not reset the recursion limits.
func (e *executorImpl) execRuleFrom(ctx context.Context, namespace, policy, rule string, injectedFacts map[string]any, caller *ExecutionContext) (output *ExecutorOutput, err error) {
	ctx, cancel, annotate := e.withEvalDeadline(ctx)
	defer cancel()
	defer func() { err = annotate(err) }()

	ctx = e.data.withDataPin(ctx)
	if caller == nil {
		// The root of the trace lists the version of all data the decision
		// read, imported policies and derive bodies included.
		var reads dataReads
		ctx, reads = withDataReads(ctx)
		defer func() {
			if read := reads.list(); len(read) > 0 && output != nil && output.RuleNode != nil {
				output.RuleNode.Meta["data"] = e.data.pinned(ctx).trace(read)
			}
		}()
	}

	// Validate exported
	p, err := e.index.ResolvePolicy(namespace, policy)
	if err != nil {
		return nil, err
	}
	if err := p.VerifyRuleExported(rule); err != nil {
		return nil, err
	}

	ec := NewExecutionContext(p, e)
	ec.inheritDepth(caller)
	defer ec.Dispose()

	// A fact error of a top-level call is a request error, not a rule failure
	// (#143): ExecPolicy returns it alone instead of one per rule. A wrongly
	// typed or missing required fact of an imported policy's `with` is one
	// too, a 400 like a caller's (#147); the rest of an imported rule's errors
	// stay the importing rule's failure.
	bindingFacts := true
	withFactError := false
	defer func() {
		if caller == nil {
			err = asRequestError(ec, bindingFacts, err)
		} else {
			err = asImportedFactError(ec, withFactError, err)
		}
	}()

	// A caller supplies a fact under its declared name; the fact is bound
	// under its alias, the identifier the policy reads (#147).
	for alias, factStatement := range p.Facts {
		factName := factStatement.Name
		// look for a value for this fact in the passed in facts map
		factValue, ok := injectedFacts[factName]

		// we do not have a value for this fact, and it is required - error
		if !ok && !factStatement.Optional {
			withFactError = true
			return nil, xerr.ErrRequiredFact(factName)
		}

		if ok {
			decodedFactValue := box.FromBoundaryAny(factValue)
			if decodedFactValue.IsNull() && !ast.AcceptsNull(factStatement.Type) {
				withFactError = true
				return nil, fmt.Errorf("fact '%s' cannot be null: %w", factName, xerr.ErrInvalidInvocation(""))
			}
			err := ec.InjectFact(ctx, alias, decodedFactValue, false, factStatement.Type)
			if err != nil {
				return nil, err
			}
		}
	}

	// A default may wait for data. A supplied fact of the wrong type, otherwise
	// found when the rule runs, must not wait with it.
	if !e.data.pinned(ctx).allReady(e.index.AllData()) {
		if err := e.checkFactTypes(ctx, ec, p); err != nil {
			return nil, err
		}
	}

	// Defaults come after the supplied facts, so a missing or null fact is
	// reported whatever a default would have done. They run in source order, so
	// a request always gets the same answer when one reads another.
	inOrder := func(a, b string) int {
		return cmp.Or(cmp.Compare(p.Facts[a].Span().From.Offset, p.Facts[b].Span().From.Offset), cmp.Compare(a, b))
	}
	for _, alias := range slices.SortedFunc(maps.Keys(p.Facts), inOrder) {
		factStatement := p.Facts[alias]
		factName := factStatement.Name
		if _, supplied := injectedFacts[factName]; !supplied && factStatement.Default != nil {
			// evaluate the default value, this will be injected into the context
			val, _, err := eval(ctx, ec, e, p, factStatement.Default)
			if stdErr.Is(err, ErrDataNotReady) {
				// Not the caller's mistake, which ErrUnresolvableFact reports.
				return nil, fmt.Errorf("default value of fact '%s': %w", factName, err)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", err.Error(), xerr.ErrUnresolvableFact(factName))
			}

			// A default that reads an omitted optional fact (or a missing field of one)
			// evaluates to undefined. That is still a fact the caller left unresolved,
			// not an internal type failure, so it is reported as one.
			if val.IsUndefined() {
				return nil, fmt.Errorf("default value is undefined: %w", xerr.ErrUnresolvableFact(factName))
			}

			if val.IsNull() && !ast.AcceptsNull(factStatement.Type) {
				return nil, fmt.Errorf("fact '%s' cannot have null default value: %w", factName, xerr.ErrInvalidInvocation(""))
			}

			// inject the default value
			if err := ec.InjectFact(ctx, alias, val, true, factStatement.Type); err != nil {
				return nil, err
			}
		}
	}

	bindingFacts = false

	// bind lets
	for k, v := range p.Lets {
		if err := ec.InjectLet(k, v); err != nil {
			return nil, err
		}
	}

	// Bind `use` modules
	if err := e.bindUses(ctx, ec, p); err != nil {
		return nil, err
	}

	decision, attachments, ruleNode, err := e.execRule(ctx, ec, namespace, policy, rule)
	// A reported rule whose whole value is a lambda is that rule's error, with
	// no decision or attachments, so it is reported as unknown. The check sits
	// here rather than in execRule because a rule referenced from inside the
	// policy may be a lambda helper, as in filter(xs, helper). It wins over an
	// attachment error: execRule evaluates attachments after the value, and
	// they are dropped here anyway.
	if decision != nil && decision.reported().Value.IsCallable() {
		err = fmt.Errorf("rule %s: %w", index.RuleFQN(namespace, policy, rule), ErrCallableDecision)
		ruleNode.SetErr(err)
		decision, attachments = nil, nil
	}
	if err != nil && decision == nil {
		decision = DecisionOf(box.Trinary(trinary.Unknown))
	}
	return &ExecutorOutput{
		PolicyName:  policy,
		Namespace:   namespace,
		RuleName:    rule,
		Decision:    decision.reported(),
		Attachments: attachments,
		RuleNode:    ruleNode,
	}, err
}

// checkFactTypes checks every fact bound in ec against its declared type.
func (e *executorImpl) checkFactTypes(ctx context.Context, ec *ExecutionContext, p *index.Policy) error {
	for name, fact := range ec.facts {
		if fact.typeRef == nil {
			// if there's no shape indication, we skip validation
			continue
		}
		stmt := p.Facts[name]
		if err := validateValueAgainstTypeRef(ctx, ec, e, p, fact.value, fact.typeRef, stmt.Span()); err != nil {
			return &factError{ec: ec, name: stmt.Name, isDefault: fact.isDefault, err: err}
		}
	}
	return nil
}

func (e *executorImpl) execRule(ctx context.Context, ec *ExecutionContext, namespace, policy, rule string) (*Decision, DecisionAttachments, *trace.Node, error) {
	// Rule entry: a rule reached through another rule, or one ExecPolicy
	// starts after the deadline, does not begin evaluating (#225).
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	thePolicy, err := e.index.ResolvePolicy(namespace, policy)
	if err != nil {
		return nil, nil, nil, err
	}

	theRule, ok := thePolicy.Rules[rule]
	if !ok {
		return nil, nil, nil, xerr.ErrRuleNotFound(index.RuleFQN(namespace, policy, rule))
	}

	// Check for infinite recursion before evaluating the rule
	if err := ec.PushRefStack(theRule.FQN.String()); err != nil {
		return nil, nil, nil, err
	}
	defer ec.PopRefStack()

	// Wrap rule evaluation in a decision node
	ctx, ruleNode, done := trace.New(ctx, theRule.Node, "rule-outcome", map[string]any{
		"namespace": namespace,
		"policy":    policy,
		"rule":      rule,
	})
	defer done()

	if err := e.checkFactTypes(ctx, ec, thePolicy); err != nil {
		return nil, nil, nil, err
	}

	d, node, err := evaluateRuleOutcome(ctx, ec, e, thePolicy, theRule)
	ruleNode.Attach(node)
	ruleNode.SetResult(box.Object(d))
	ruleNode.SetErr(err)
	if err != nil {
		return d, nil, ruleNode, err
	}

	// Compute attachment values if exported
	attachments := map[string]box.Value{}
	if ex, ok := thePolicy.RuleExports[rule]; ok {
		for _, attachment := range ex.Attachments {
			ctx, attachmentNode, done := trace.New(ctx, attachment.Value, "attachment", map[string]any{
				"name": attachment.Name,
			})
			defer done()

			v, node, err := eval(ctx, ec, e, thePolicy, attachment.Value)
			attachmentNode.Attach(node)
			if err != nil {
				// The failing attachment and its error stay in the rule's
				// trace, so the trace shows where the rule failed (#143).
				attachmentNode.SetErr(err)
				ruleNode.Attach(attachmentNode)
				ruleNode.SetErr(err)
				return d, attachments, ruleNode, err
			}
			attachments[attachment.Name] = v
			attachmentNode.SetResult(v)
			ruleNode.Attach(attachmentNode)
			continue
		}
	}

	return d, attachments, ruleNode, nil
}

// loadJSInstance builds a fresh VM and loads the module into it. The instance
// carries the module's whole exports object; restriction to the names a `use`
// asked for happens per binding (see ModuleBinding.lookupExport).
func (e *executorImpl) loadJSInstance(ctx context.Context, ms *js.ModuleSpec, start time.Time) (*JSInstance, error) {
	// Fresh VM with its own require cache; the compiled program is reused.
	ar := js.NewAliasRuntime(e.jsRegistry, ms.Dir)
	// Pin time before any module code runs, so top-level code and calls agree.
	js.SetExecutionStart(ar.VM, start)
	if err := ar.SetupStdLib(ctx, e.index.Pack); err != nil {
		return nil, err
	}

	// Load the top-level module (exports object)
	exObj, err := ar.Require(ctx, ms.Dir, ms.KeyOrPath())
	if err != nil {
		return nil, err
	}
	// Capturing the export keys may run a Proxy ownKeys trap, so it runs under
	// the deadline too.
	var instance *JSInstance
	if err := runGuardedJS(ctx, ar.VM, func() error {
		instance = newJSInstance(ar.VM, exObj)
		return nil
	}); err != nil {
		return nil, err
	}
	return instance, nil
}

func (e *executorImpl) bindUses(ctx context.Context, ec *ExecutionContext, p *index.Policy) error {
	fileDir, err := filepath.Abs(filepath.Dir(p.FilePath))
	if err != nil {
		return err
	}

	for alias, use := range p.Uses {
		ms, err := e.jsRegistry.PrepareUse(use.RelativeFrom, use.LibFrom, fileDir)
		if err != nil {
			return err
		}

		// Resolve and ensure program exists
		binding, err := e.getModuleBinding(ctx, use, ms)
		if err != nil {
			return err
		}

		ec.BindModule(alias, binding)
	}
	return nil
}

// getModuleBinding returns the binding for one `use` statement. The loaded
// module is shared by every `use` of the same path; the export
// projection and the "missing required export" check belong to this `use` alone.
func (e *executorImpl) getModuleBinding(ctx context.Context, use *ast.UseStatement, ms *js.ModuleSpec) (*ModuleBinding, error) {
	module, err := e.getModule(ctx, ms)
	if err != nil {
		return nil, err
	}
	if err := module.checkExports(ctx, use.Modules); err != nil {
		return nil, err
	}
	return &ModuleBinding{
		CanonicalKey: module.key,
		Alias:        use.As,
		exports:      slices.Clone(use.Modules),
		module:       module,
	}, nil
}

// getModule returns the shared module for ms, keyed by path alone. The first
// caller loads it (compiling the program once and running it in a probe VM);
// concurrent callers wait for that load, and later callers reuse the result for
// the executor's lifetime. Calls then run in fresh VMs (see jsModule).
func (e *executorImpl) getModule(ctx context.Context, ms *js.ModuleSpec) (*jsModule, error) {
	key := ms.KeyOrPath()
	for {
		e.modulesMu.Lock()
		if e.modulesClosed {
			e.modulesMu.Unlock()
			return nil, ErrExecutorClosed
		}
		if e.modules == nil {
			// A zero-value executor (as tests build by hand) has no map yet;
			// after Close the modulesClosed check above returns first.
			e.modules = map[string]*moduleLoad{}
		}
		l, ok := e.modules[key]
		if !ok {
			l = &moduleLoad{done: make(chan struct{})}
			e.modules[key] = l
			e.modulesMu.Unlock()
			return e.loadModule(ctx, key, ms, l)
		}
		e.modulesMu.Unlock()

		select {
		case <-l.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// A load that failed only because its own caller's context ended says
		// nothing about this caller; try again with this caller's context.
		if l.err != nil && ctx.Err() == nil && isContextError(l.err) {
			continue
		}
		return l.module, l.err
	}
}

// loadModule performs the single load for l and publishes the result. A failed
// load is not cached, so a later evaluation retries it.
func (e *executorImpl) loadModule(ctx context.Context, key string, ms *js.ModuleSpec, l *moduleLoad) (*jsModule, error) {
	load := func(ctx context.Context, start time.Time) (*JSInstance, error) {
		return e.loadJSInstance(ctx, ms, start)
	}
	e.moduleLoads.Add(1)
	module, err := newJSModule(ctx, key, load)
	if err == nil && ctx.Err() != nil {
		// The loader's context ended while it loaded. Whether the load still
		// finished, and whether its probe kept a fired interrupt (#194), is
		// down to timing, so do not cache it: the next caller, or a waiter with
		// a live context, loads again under its own context.
		module, err = nil, ctx.Err()
	}

	e.modulesMu.Lock()
	if err != nil {
		if e.modules[key] == l {
			delete(e.modules, key)
		}
	} else if e.modulesClosed {
		module.close()
		module, err = nil, ErrExecutorClosed
	}
	l.module, l.err = module, err
	close(l.done)
	e.modulesMu.Unlock()
	return module, err
}

func isContextError(err error) bool {
	return stdErr.Is(err, context.Canceled) || stdErr.Is(err, context.DeadlineExceeded)
}

// evaluateRuleOutcome drives rule evaluation and returns (value, node, error):
// the rule's guard, body and default.
func evaluateRuleOutcome(ctx context.Context, ec *ExecutionContext, e *executorImpl, p *index.Policy, r *index.Rule) (*Decision, *trace.Node, error) {
	ctx, rn, done := trace.New(ctx, r.Node, "rule", map[string]any{
		"name": r.Name,
	})
	defer done()

	d, err := evaluateRuleBase(ctx, ec, e, p, r, rn)
	return d, rn, err
}

// evaluateRuleBase evaluates the rule's guard, body and default, attaching
// their trace nodes to rn. A value the rule's body or default produces is
// checked against the rule's declared type, when it has one.
func evaluateRuleBase(ctx context.Context, ec *ExecutionContext, e *executorImpl, p *index.Policy, r *index.Rule, rn *trace.Node) (*Decision, error) {
	// `when` gate: (`when` is `true` by default)
	whenVal := trinary.True

	// evaluate the when gate
	if r.When != nil {
		ctx, wn, done := trace.New(ctx, r.When, "rule-when", map[string]any{})
		defer done()

		cond, condNode, err := eval(ctx, ec, e, p, r.When)
		wn.Attach(condNode)
		if err != nil {
			wn.SetErr(err)
			return nil, err
		}
		whenVal = box.TrinaryFrom(cond)
		rn.Attach(wn)
	}

	if !whenVal.IsTrue() {
		// the default response is NA
		theDefault := DecisionOf(box.Trinary(trinary.Unknown))

		// we have a default expression
		if r.Default != nil {
			ctx, dn, done := trace.New(ctx, r.Default, "rule-default", map[string]any{})
			defer done()

			// evaluate the default expression
			val, defNode, err := eval(ctx, ec, e, p, r.Default)
			dn.Attach(defNode).SetResult(val).SetErr(err)

			rn.Attach(dn)
			// An error in the default expression is the rule's error,
			// never a silent unknown (#148).
			if err != nil {
				return nil, err
			}
			if verr := validateRuleValue(ctx, ec, e, p, r, val, r.Default.Span()); verr != nil {
				dn.SetErr(verr)
				return nil, verr
			}
			theDefault = DecisionOf(val)
		}
		return theDefault, nil
	}

	// The default covers only a `when` that does not hold: a body that
	// yields undefined stays unknown, and a body error stays an error (#148).

	ctx, rb, done := trace.New(ctx, r.Body, "rule-body", map[string]any{})
	defer done()

	val, bodyNode, err := eval(ctx, ec, e, p, r.Body)
	rb.Attach(bodyNode).SetResult(val).SetErr(err)
	rn.Attach(rb)
	if err == nil {
		if verr := validateRuleValue(ctx, ec, e, p, r, val, r.Body.Span()); verr != nil {
			rb.SetErr(verr)
			return nil, verr
		}
	}

	// Coerce to a *Decision using tristate.From(val)
	return DecisionOf(val), err
}

// firstDeclaredError returns the error, of errs keyed by rule name, of the
// rule declared earliest in p; rules not found among the statements come
// after, by name. The choice does not depend on goroutine completion order.
func firstDeclaredError(p *index.Policy, errs map[string]error) error {
	order := make(map[string]int, len(p.Statements))
	for i, stmt := range p.Statements {
		if rule, ok := stmt.(*ast.RuleStatement); ok {
			if _, seen := order[rule.RuleName]; !seen {
				order[rule.RuleName] = i
			}
		}
	}
	names := slices.Collect(maps.Keys(errs))
	slices.SortFunc(names, func(a, b string) int {
		ia, aok := order[a]
		ib, bok := order[b]
		switch {
		case aok && bok && ia != ib:
			return cmp.Compare(ia, ib)
		case aok != bok:
			if aok {
				return -1
			}
			return 1
		}
		return cmp.Compare(a, b)
	})
	return errs[names[0]]
}
