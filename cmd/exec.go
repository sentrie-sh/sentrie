// SPDX-FileCopyrightText: © 2026 Binaek Sarkar <binaek89@gmail.com>
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/binaek/cling"
	"github.com/sentrie-sh/sentrie/box"
	"github.com/sentrie-sh/sentrie/index"
	"github.com/sentrie-sh/sentrie/loader"
	"github.com/sentrie-sh/sentrie/ports"
	"github.com/sentrie-sh/sentrie/runtime"
	"github.com/sentrie-sh/sentrie/trinary"
)

func addExecCmd(cli *cling.CLI) {
	cli.WithCommand(
		cling.NewCommand("exec", execCmd).
			WithArgument(cling.NewStringCmdInput("rule").
				WithDescription("Rule to execute").
				AsArgument(),
			).
			WithFlag(cling.
				NewStringCmdInput("pack-location").
				WithDefault(".").
				WithDescription("Pack directory to load").
				AsFlag(),
			).
			WithFlag(cling.
				NewStringCmdInput("output").
				WithDefault("table").
				WithValidator(cling.NewEnumValidator("table", "json")).
				WithDescription("Output format to use. One of: table, json").
				AsFlag(),
			).
			WithFlag(cling.
				NewStringCmdInput("fact-file").
				WithDefault("").
				WithDescription("File to load facts from").
				AsFlag(),
			).
			WithFlag(cling.
				NewStringCmdInput("facts").
				WithDefault("{}").
				WithDescription("Facts to execute the rule with").
				AsFlag(),
			).
			WithFlag(evalTimeoutFlag()).
			WithFlag(dataFileFlag()).
			WithFlag(runFlag()).
			WithFlag(devCapabilitiesFlag()).
			WithFlag(skipEngineCheckFlag()),
	)
}

type execCmdArgs struct {
	PackLocation    string `cling-name:"pack-location"`
	Rule            string `cling-name:"rule"`
	Facts           string `cling-name:"facts"`
	FactFile        string `cling-name:"fact-file"`
	DataFile        string `cling-name:"data-file"`
	Output          string `cling-name:"output"`
	EvalTimeout     string `cling-name:"eval-timeout"`
	Run             string `cling-name:"run"`
	DevCapabilities bool   `cling-name:"dev-capabilities"`
	SkipEngineCheck bool   `cling-name:"skip-engine-check"`
}

// decodeFacts decodes the JSON object of facts that exec or bench was given.
// source names it in the error of a number that is out of range.
func decodeFacts(content []byte, source string) (map[string]any, error) {
	var facts map[string]any
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber() // keep integers beyond 2^53 exact (#166)
	if err := decoder.Decode(&facts); err != nil {
		return nil, err
	}
	if err := box.CheckJSONNumbers(facts); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return facts, nil
}

func execCmd(ctx context.Context, args []string) error {
	input := execCmdArgs{}
	if err := cling.Hydrate(ctx, args, &input); err != nil {
		return err
	}
	if err := checkGrantFlags(args); err != nil {
		return err
	}

	factFileMap := make(map[string]any)
	// if the fact file is provided, load the facts from the file
	if input.FactFile != "" {
		content, err := os.ReadFile(input.FactFile)
		if err != nil {
			return err
		}
		if factFileMap, err = decodeFacts(content, "fact file"); err != nil {
			return err
		}
	}

	pack, err := loader.LoadPack(ctx, input.PackLocation)
	if err != nil {
		return err
	}
	if err := checkEngine(pack, input.SkipEngineCheck, os.Stderr); err != nil {
		return err
	}
	if err := printUnenforcedPermissionWarnings(os.Stderr, pack); err != nil {
		return err
	}

	idx := index.CreateIndex()

	if err := idx.SetPack(ctx, pack); err != nil {
		return err
	}

	programs, err := loader.LoadPrograms(ctx, pack)
	if err != nil {
		return err
	}

	for _, program := range programs {
		if err := idx.AddProgram(ctx, program); err != nil {
			return err
		}
	}

	if err := idx.Validate(ctx); err != nil {
		return err
	}

	evalTimeout, err := parseEvalTimeout(input.EvalTimeout)
	if err != nil {
		return err
	}

	rf, err := resolveRunfile(input.Run, input.DevCapabilities, os.Stderr)
	if err != nil {
		return err
	}
	if err := ports.Check(rf, idx); err != nil {
		return err
	}

	exec, err := newGrantedExecutor(ctx, os.Stderr, idx, rf.Capabilities, runtime.WithEvalTimeout(evalTimeout))
	if err != nil {
		return err
	}
	defer func() { _ = exec.Close() }()
	if err := loadDataOnce(ctx, os.Stderr, exec, rf, input.DataFile); err != nil {
		return err
	}

	factFlagMap, err := decodeFacts([]byte(input.Facts), "facts")
	if err != nil {
		return err
	}

	// --facts is merged over --fact-file: objects deeply, anything else,
	// lists included, replaced (#147).
	facts := mergeFacts(mergeFacts(nil, factFileMap), factFlagMap)

	namespace, policy, rule, err := exec.Index().ResolveSegments(input.Rule)
	if err != nil {
		return err
	}

	var outputs []*runtime.ExecutorOutput
	var runErr error
	if len(rule) == 0 {
		outputs, runErr = exec.ExecPolicy(ctx, namespace, policy, facts)
	} else {
		output, err := exec.ExecRule(ctx, namespace, policy, rule, facts)
		outputs = []*runtime.ExecutorOutput{output}
		runErr = err
	}

	// A policy whose rules ran prints every rule's result, the failed ones
	// with their errors, and then exits non-zero (#143). Any other failure,
	// including a named rule's, is the error alone.
	var ruleErrs runtime.RuleErrors
	if runErr != nil && (len(rule) != 0 || !errors.As(runErr, &ruleErrs)) {
		return runErr
	}

	if input.Output == "json" {
		if err := formatOutputJSON(outputs); err != nil {
			return err
		}
	} else {
		formatOutputTable(outputs)
	}
	if len(ruleErrs) > 0 {
		return fmt.Errorf("%d of %d rules failed", len(ruleErrs), len(outputs))
	}
	return nil
}

// mergeFacts merges src over dst and returns dst (a new map when dst is nil).
// Where both hold an object under a key, the objects are merged the same way;
// any other value from src, a list included, replaces dst's. Nested objects
// from dst are copied, never written to.
func mergeFacts(dst, src map[string]any) map[string]any {
	if dst == nil {
		dst = make(map[string]any, len(src))
	}
	for k, v := range src {
		srcObj, srcIsObj := v.(map[string]any)
		dstObj, dstIsObj := dst[k].(map[string]any)
		if srcIsObj && dstIsObj {
			dst[k] = mergeFacts(mergeFacts(nil, dstObj), srcObj)
			continue
		}
		dst[k] = v
	}
	return dst
}

type ExecutorOutputMap map[string]map[string]map[string]*runtime.ExecutorOutput

func sortOutputs(outputs []*runtime.ExecutorOutput) ExecutorOutputMap {
	m := ExecutorOutputMap{}

	for _, output := range outputs {
		if _, ok := m[output.Namespace]; !ok {
			m[output.Namespace] = map[string]map[string]*runtime.ExecutorOutput{}
		}

		if _, ok := m[output.Namespace][output.PolicyName]; !ok {
			m[output.Namespace][output.PolicyName] = map[string]*runtime.ExecutorOutput{}
		}

		if _, ok := m[output.Namespace][output.PolicyName][output.RuleName]; !ok {
			m[output.Namespace][output.PolicyName][output.RuleName] = output
		}
	}

	return m
}

// formatOutputJSON writes the decisions as indented JSON. Encoding can fail,
// for example on a non-finite number produced by arithmetic, and that failure
// is returned rather than leaving stdout empty with a zero exit status.
func formatOutputJSON(m []*runtime.ExecutorOutput) error {
	enc := json.NewEncoder(JSONWriter(os.Stdout))
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return fmt.Errorf("encoding output: %w", err)
	}
	return nil
}

// formatOutputTable formats the decision output in the specified format
//
// Examples:
//
// Namespace: my_first_policy
// Policy:    user_access
// Rules:
//
//	✓ allow_admin: true
//	✓ allow_user: true
//
// Values:
//
//	✓ allow_admin: true
//	✓ allow_user: true
//
// Attachments:
//
//	 allow_admin:
//		  NAME: VALUE
//	 allow_user:
//		  NAME: VALUE
//		  NAME:
//		    listvalue1
//		    listvalue2
//		  NAME:
//		    mapKey1: mapValue1
//		    mapKey2: mapValue2
func formatOutputTable(x []*runtime.ExecutorOutput) {
	m := sortOutputs(x)
	for namespace, policies := range m {
		fmt.Printf("Namespace: %s\n", namespace)
		for policyName, policyData := range policies {
			fmt.Printf("Policy:    %s\n", policyName)
			fmt.Println()
			fmt.Printf("Rules:     \n")
			for ruleName, ruleData := range policyData {
				fmt.Printf("  ✓ %s: %s\n", ruleName, formatDecision(ruleData.Decision))
			}
			fmt.Println()
			fmt.Printf("Values:    \n")
			for ruleName, ruleData := range policyData {
				fmt.Printf("  ✓ %s: %s\n", ruleName, oneLine(ruleData.Decision.Value))
			}
			fmt.Println()

			numErrors := 0
			for _, ruleData := range policyData {
				if ruleData.Error != nil {
					numErrors++
				}
			}
			if numErrors > 0 {
				fmt.Printf("Errors:    \n")
				for ruleName, ruleData := range policyData {
					if ruleData.Error != nil {
						fmt.Printf("  ! %s: %s\n", ruleName, oneLine(ruleData.Error.Detail))
					}
				}
				fmt.Println()
			}

			numAttachments := 0
			for _, ruleData := range policyData {
				numAttachments += len(ruleData.Attachments)
			}

			if numAttachments > 0 {
				fmt.Printf("Attachments: \n")
				for ruleName, ruleData := range policyData {
					if len(ruleData.Attachments) == 0 {
						continue
					}
					fmt.Printf("  ✓ %s:\n", ruleName)
					for name, value := range ruleData.Attachments {
						formatAttachment(name, value, 0)
					}
				}
				fmt.Println()
			}

		}
	}
}

// formatDecision formats the decision state with appropriate symbols
func formatDecision(decision any) string {
	if _, ok := decision.(trinary.HasTrinary); ok {
		return formatTrinaryState(decision)
	}

	if _, ok := decision.(trinary.Value); ok {
		return formatTrinaryState(decision)
	}

	return "• Unknown"
}

// formatTrinaryState formats trinary values with symbols
func formatTrinaryState(state any) string {
	switch state {
	case trinary.True:
		return "✓ True"
	case trinary.False:
		return "⨯ False"
	case trinary.Unknown:
		return "• Unknown"
	default:
		return formatTrinaryState(trinary.From(state))
	}
}

// formatAttachment formats attachment values with proper indentation
func formatAttachment(name string, attachment any, indent int) {
	indentStr := strings.Repeat(" ", indent)
	name = oneLine(name) // a key of a dict can come from outside too
	if boxed, ok := attachment.(box.Value); ok {
		if boxed.IsUndefined() {
			fmt.Printf("%s     %s: undefined\n", indentStr, name)
			return
		}
		if list, lok := boxed.ListValue(); lok {
			fmt.Printf("%s     %s:\n", indentStr, name)
			for _, item := range list {
				fmt.Printf("%s      - %s\n", indentStr, oneLine(item))
			}
			return
		}
		if m, mok := boxed.DictValue(); mok {
			fmt.Printf("%s     %s:\n", indentStr, name)
			for key, val := range m {
				formatAttachment(key, val, indent+1)
			}
			return
		}
		fmt.Printf("%s     %s: %s\n", indentStr, name, oneLine(boxed))
		return
	}
	if list, ok := attachment.([]any); ok {
		fmt.Printf("%s     %s:\n", indentStr, name)
		for _, item := range list {
			fmt.Printf("%s      - %s\n", indentStr, oneLine(item))
		}
		return
	}

	if m, ok := attachment.(map[string]any); ok {
		fmt.Printf("%s     %s:\n", indentStr, name)
		for key, val := range m {
			formatAttachment(key, val, indent+1)
		}
		return
	}

	fmt.Printf("%s     %s: %s\n", indentStr, name, oneLine(attachment))
}
