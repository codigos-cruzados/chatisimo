// Package chatisimo_test checks repository-level configuration invariants.
package chatisimo_test

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	orcaConfigPath          = "orca.yaml"
	miseConfigPath          = "mise.toml"
	agentsDocPath           = "AGENTS.md"
	expectedStartupPolicy   = "wait-for-setup"
	expectedSetupFirstLine  = "mise trust"
	expectedSetupSecondLine = "mise install"
)

var (
	shellOnlyTokenPattern = regexp.MustCompile(`(&&|\|\||;|\||\$\(|\$\{|` + "`" + `|<<|>>|<|>|\$[A-Za-z_])`)
	shellOnlyLeadPattern  = regexp.MustCompile(`^(?:#!|#|export\s+|source\s+|eval\s+|\.\s+|unset\s+|set\s+-)`)
)

type parsedOrcaConfig struct {
	hasScripts       bool
	hasSetup         bool
	setupLines       []string
	hasStartupPolicy bool
	startupPolicy    string
}

func TestOrcaConfigMatchesRepoBootstrap(t *testing.T) {
	orcaRaw, err := os.ReadFile(orcaConfigPath)
	if err != nil {
		t.Fatalf("read %s: %v", orcaConfigPath, err)
	}
	miseRaw, err := os.ReadFile(miseConfigPath)
	if err != nil {
		t.Fatalf("read %s: %v", miseConfigPath, err)
	}
	agentsRaw, err := os.ReadFile(agentsDocPath)
	if err != nil {
		t.Fatalf("read %s: %v", agentsDocPath, err)
	}

	var problems []error
	if err := validateOrcaConfig(orcaRaw); err != nil {
		problems = append(problems, err)
	}
	if err := validateRepoBootstrap(miseRaw, agentsRaw); err != nil {
		problems = append(problems, err)
	}
	if len(problems) > 0 {
		t.Fatalf("orca.yaml drift check failed:\n%v", errors.Join(problems...))
	}
}

func TestValidateOrcaConfig(t *testing.T) {
	validBase := strings.Join([]string{
		"# Keep per-worktree setup to mise only.",
		"scripts:",
		"  setup: |",
		"    mise trust",
		"    mise install",
		"setupAgentStartupPolicy: wait-for-setup",
		"",
	}, "\n")

	cases := []struct {
		name    string
		input   string
		wantErr string
	}{
		{
			name:  "accepts canonical config with literal block scalar",
			input: validBase,
		},
		{
			name: "accepts literal strip block scalar with blank line",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |-",
				"    mise trust",
				"",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
		},
		{
			name:    "rejects empty file",
			input:   "",
			wantErr: "empty",
		},
		{
			name:    "rejects invalid utf-8",
			input:   validBase + string([]byte{0xff, 0xfe}),
			wantErr: "valid UTF-8",
		},
		{
			name:    "rejects crlf line endings",
			input:   strings.ReplaceAll(validBase, "\n", "\r\n"),
			wantErr: "LF line endings",
		},
		{
			name:    "rejects missing trailing newline",
			input:   strings.TrimSuffix(validBase, "\n"),
			wantErr: "trailing newline",
		},
		{
			name: "rejects tab indentation",
			input: strings.Join([]string{
				"scripts:",
				"\tsetup: |",
				"\t\tmise trust",
				"\t\tmise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "tab indentation",
		},
		{
			name: "rejects duplicate top-level key",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "duplicate key",
		},
		{
			name: "rejects unknown top-level key",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"extra: true",
				"",
			}, "\n"),
			wantErr: "unknown top-level key",
		},
		{
			name: "rejects duplicate nested scripts key",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"  setup: mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "duplicate scripts key",
		},
		{
			name: "rejects unknown nested scripts key",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"  archive: echo done",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "unknown scripts key",
		},
		{
			name: "rejects flow mapping on scripts",
			input: strings.Join([]string{
				"scripts: { setup: \"mise install\" }",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "block mapping",
		},
		{
			name: "rejects folded scalar header",
			input: strings.Join([]string{
				"scripts:",
				"  setup: >",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "literal block scalar",
		},
		{
			name: "rejects unclosed quote on startup policy",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: \"wait-for-setup",
				"",
			}, "\n"),
			wantErr: "unmatched quote",
		},
		{
			name: "rejects wrong startup policy",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: ignore",
				"",
			}, "\n"),
			wantErr: "must be wait-for-setup",
		},
		{
			name: "rejects missing startup policy",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"",
			}, "\n"),
			wantErr: "missing setupAgentStartupPolicy",
		},
		{
			name: "rejects missing scripts block",
			input: strings.Join([]string{
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "missing scripts",
		},
		{
			name: "rejects missing mise trust",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "must run [mise trust mise install]",
		},
		{
			name: "rejects reversed setup command order",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise install",
				"    mise trust",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "must run [mise trust mise install]",
		},
		{
			name: "rejects lefthook install in setup",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"    lefthook install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "must run [mise trust mise install]",
		},
		{
			name: "rejects inline shell chaining",
			input: strings.Join([]string{
				"scripts:",
				"  setup: mise trust && mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "shell-specific syntax",
		},
		{
			name: "rejects comment inside setup block scalar",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    # fails in cmd.exe",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "shell-specific syntax",
		},
		{
			name: "rejects command substitution in setup",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    $(mise install)",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "shell-specific syntax",
		},
		{
			name: "rejects export in setup",
			input: strings.Join([]string{
				"scripts:",
				"  setup: |",
				"    export MISE_YES=1",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "shell-specific syntax",
		},
		{
			name: "rejects inconsistent indentation in scripts block",
			input: strings.Join([]string{
				"scripts:",
				"    setup: |",
				"      mise trust",
				"      mise install",
				"  other: value",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "inconsistent indentation",
		},
		{
			name: "rejects stray indented line at top level",
			input: strings.Join([]string{
				"  stray: value",
				"scripts:",
				"  setup: |",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "unexpected indentation",
		},
		{
			name: "rejects list item under scripts",
			input: strings.Join([]string{
				"scripts:",
				"  - mise trust",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "expected key: value",
		},
		{
			name: "rejects extra header tokens after block scalar",
			input: strings.Join([]string{
				"scripts:",
				"  setup: | extra",
				"    mise trust",
				"    mise install",
				"setupAgentStartupPolicy: wait-for-setup",
				"",
			}, "\n"),
			wantErr: "literal block scalar",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOrcaConfig([]byte(tc.input))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected valid config, got error: %v", err)
				}

				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func TestValidateRepoBootstrap(t *testing.T) {
	validMise := "[tools]\ngo = \"1.27.5\"\n"
	validAgents := "| Task | Command |\n|---|---|\n| Install the toolchain | `mise install` |\n"

	cases := []struct {
		name      string
		miseRaw   string
		agentsRaw string
		wantErr   string
	}{
		{
			name:      "accepts matching mise.toml and AGENTS.md",
			miseRaw:   validMise,
			agentsRaw: validAgents,
		},
		{
			name:      "rejects mise.toml without tools section",
			miseRaw:   "[env]\n_.file = \".env\"\n",
			agentsRaw: validAgents,
			wantErr:   "missing [tools]",
		},
		{
			name:      "rejects mise.toml with empty tools section",
			miseRaw:   "[tools]\n# commented out\n\n[env]\n_.file = \".env\"\n",
			agentsRaw: validAgents,
			wantErr:   "no tool entries",
		},
		{
			name:      "rejects AGENTS.md without install toolchain row",
			miseRaw:   validMise,
			agentsRaw: "| Task | Command |\n| Build | `go build ./...` |\n",
			wantErr:   "Install the toolchain",
		},
		{
			name:      "rejects AGENTS.md whose bootstrap drifted off mise install",
			miseRaw:   validMise,
			agentsRaw: "| Task | Command |\n| Install the toolchain | `asdf install` |\n",
			wantErr:   "mise install",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRepoBootstrap([]byte(tc.miseRaw), []byte(tc.agentsRaw))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected valid bootstrap, got error: %v", err)
				}

				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func validateOrcaConfig(raw []byte) error {
	var problems []error
	if len(raw) == 0 {
		return errors.New("orca.yaml is empty")
	}
	if !utf8.Valid(raw) {
		problems = append(problems, errors.New("orca.yaml must be valid UTF-8"))
	}
	text := string(raw)
	if strings.ContainsRune(text, '\r') {
		problems = append(problems, errors.New("orca.yaml must use LF line endings"))
	}
	if !strings.HasSuffix(text, "\n") {
		problems = append(problems, errors.New("orca.yaml must end with a trailing newline"))
	}

	cfg, parseProblems := parseOrcaYAML(strings.TrimSuffix(text, "\n"))
	problems = append(problems, parseProblems...)
	problems = append(problems, validateParsedOrcaConfig(cfg)...)

	if len(problems) > 0 {
		return errors.Join(problems...) //nolint:wrapcheck // joins this validator's own errors
	}

	return nil
}

func parseOrcaYAML(text string) (parsedOrcaConfig, []error) {
	var cfg parsedOrcaConfig
	var problems []error
	lines := strings.Split(text, "\n")

	for i := 0; i < len(lines); {
		lineNum := i + 1
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			i++

			continue
		}
		if hasLeadingTab(line) {
			problems = append(problems, fmt.Errorf("line %d: tab indentation is not allowed", lineNum))
			i++

			continue
		}

		indent := countLeadingSpaces(line)
		if indent > 0 {
			problems = append(problems, fmt.Errorf("line %d: unexpected indentation at top level", lineNum))
			i++

			continue
		}

		key, rawVal, ok := splitYAMLMapping(trimmed)
		if !ok {
			problems = append(problems, fmt.Errorf("line %d: expected key: value mapping", lineNum))
			i++

			continue
		}

		switch key {
		case "scripts":
			if cfg.hasScripts {
				problems = append(problems, fmt.Errorf("line %d: duplicate key %q", lineNum, key))
			}
			cfg.hasScripts = true
			if rawVal != "" && !isYAMLComment(rawVal) {
				problems = append(problems, fmt.Errorf("line %d: scripts must be a block mapping", lineNum))
				i++

				continue
			}
			nextIdx, scriptProblems := parseScriptsBlock(lines, i+1, &cfg)
			problems = append(problems, scriptProblems...)
			i = nextIdx
		case "setupAgentStartupPolicy":
			if cfg.hasStartupPolicy {
				problems = append(problems, fmt.Errorf("line %d: duplicate key %q", lineNum, key))
			}
			cfg.hasStartupPolicy = true
			val, err := parseYAMLScalar(rawVal)
			if err != nil {
				problems = append(problems, fmt.Errorf("line %d: setupAgentStartupPolicy: %w", lineNum, err))
			} else {
				cfg.startupPolicy = val
			}
			i++
		default:
			problems = append(problems, fmt.Errorf("line %d: unknown top-level key %q", lineNum, key))
			i++
		}
	}

	return cfg, problems
}

func parseScriptsBlock(lines []string, start int, cfg *parsedOrcaConfig) (int, []error) {
	var problems []error
	scriptsIndent := -1
	i := start

	for i < len(lines) {
		lineNum := i + 1
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			i++

			continue
		}
		if hasLeadingTab(line) {
			problems = append(problems, fmt.Errorf("line %d: tab indentation is not allowed", lineNum))
			i++

			continue
		}

		indent := countLeadingSpaces(line)
		if indent == 0 {
			break
		}
		if scriptsIndent == -1 {
			scriptsIndent = indent
		} else if indent != scriptsIndent {
			problems = append(problems, fmt.Errorf("line %d: inconsistent indentation under scripts", lineNum))
		}

		key, rawVal, ok := splitYAMLMapping(trimmed)
		if !ok {
			problems = append(problems, fmt.Errorf("line %d: expected key: value under scripts", lineNum))
			i++

			continue
		}
		if key != "setup" {
			problems = append(problems, fmt.Errorf("line %d: unknown scripts key %q", lineNum, key))
			i++

			continue
		}
		if cfg.hasSetup {
			problems = append(problems, fmt.Errorf("line %d: duplicate scripts key %q", lineNum, key))
		}
		cfg.hasSetup = true

		isBlockHeader := strings.HasPrefix(rawVal, "|") || strings.HasPrefix(rawVal, ">")
		if isBlockHeader {
			isLiteralHeader := rawVal == "|" || rawVal == "|-"
			if !isLiteralHeader {
				problems = append(problems, fmt.Errorf("line %d: setup must use a literal block scalar (| or |-)", lineNum))
			}
			nextIdx, bodyLines, bodyProblems := parseBlockScalar(lines, i+1, indent)
			problems = append(problems, bodyProblems...)
			cfg.setupLines = bodyLines
			i = nextIdx

			continue
		}

		val, err := parseYAMLScalar(rawVal)
		if err != nil {
			problems = append(problems, fmt.Errorf("line %d: setup: %w", lineNum, err))
		} else if strings.TrimSpace(val) != "" {
			cfg.setupLines = []string{strings.TrimSpace(val)}
		}
		i++
	}

	return i, problems
}

func parseBlockScalar(lines []string, start, parentIndent int) (int, []string, []error) {
	var body []string
	var problems []error
	i := start

	for i < len(lines) {
		lineNum := i + 1
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			i++

			continue
		}
		if hasLeadingTab(line) {
			problems = append(problems, fmt.Errorf("line %d: tab indentation is not allowed", lineNum))
			i++

			continue
		}

		indent := countLeadingSpaces(line)
		if indent <= parentIndent {
			break
		}
		body = append(body, trimmed)
		i++
	}

	return i, body, problems
}

func validateParsedOrcaConfig(cfg parsedOrcaConfig) []error {
	var problems []error
	switch {
	case !cfg.hasScripts:
		problems = append(problems, errors.New("missing scripts block"))
	case !cfg.hasSetup:
		problems = append(problems, errors.New("missing scripts.setup"))
	default:
		for idx, cmd := range cfg.setupLines {
			if err := checkCrossPlatformCommand(cmd); err != nil {
				problems = append(problems, fmt.Errorf("scripts.setup line %d: %w", idx+1, err))
			}
		}
		expected := []string{expectedSetupFirstLine, expectedSetupSecondLine}
		if !slices.Equal(cfg.setupLines, expected) {
			problems = append(problems, fmt.Errorf("scripts.setup must run %v, got %v", expected, cfg.setupLines))
		}
	}

	if !cfg.hasStartupPolicy {
		problems = append(problems, errors.New("missing setupAgentStartupPolicy"))
	} else if cfg.startupPolicy != expectedStartupPolicy {
		problems = append(problems, fmt.Errorf("setupAgentStartupPolicy must be %s, got %q", expectedStartupPolicy, cfg.startupPolicy))
	}

	return problems
}

func checkCrossPlatformCommand(cmd string) error {
	isShellSpecific := shellOnlyTokenPattern.MatchString(cmd) || shellOnlyLeadPattern.MatchString(cmd)
	if isShellSpecific {
		return fmt.Errorf("command %q uses shell-specific syntax", cmd)
	}

	return nil
}

func validateRepoBootstrap(miseRaw, agentsRaw []byte) error {
	var problems []error
	if err := checkMiseTools(string(miseRaw)); err != nil {
		problems = append(problems, err)
	}
	if err := checkAgentsToolchainRow(string(agentsRaw)); err != nil {
		problems = append(problems, err)
	}
	if len(problems) > 0 {
		return errors.Join(problems...) //nolint:wrapcheck // joins this validator's own errors
	}

	return nil
}

func checkMiseTools(text string) error {
	inTools := false
	sawTools := false
	toolCount := 0

	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			inTools = trimmed == "[tools]"
			if inTools {
				sawTools = true
			}

			continue
		}
		if inTools && strings.Contains(trimmed, "=") {
			toolCount++
		}
	}

	if !sawTools {
		return errors.New("mise.toml is missing [tools] section")
	}
	if toolCount == 0 {
		return errors.New("mise.toml [tools] section has no tool entries")
	}

	return nil
}

func checkAgentsToolchainRow(text string) error {
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "| Install the toolchain |") {
			continue
		}
		if !strings.Contains(trimmed, "`mise install`") {
			return fmt.Errorf("AGENTS.md Install the toolchain row must contain `mise install`, got %q", trimmed)
		}

		return nil
	}

	return errors.New("AGENTS.md is missing Install the toolchain row")
}

func splitYAMLMapping(trimmed string) (string, string, bool) {
	colon := strings.IndexByte(trimmed, ':')
	if colon <= 0 {
		return "", "", false
	}
	key := strings.TrimSpace(trimmed[:colon])
	rest := trimmed[colon+1:]
	if key == "" || strings.ContainsAny(key, " \t") {
		return "", "", false
	}
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", "", false
	}

	return key, strings.TrimSpace(rest), true
}

func parseYAMLScalar(raw string) (string, error) {
	if raw == "" || isYAMLComment(raw) {
		return "", errors.New("empty value")
	}

	isDoubleQuoted := strings.HasPrefix(raw, `"`)
	isSingleQuoted := strings.HasPrefix(raw, `'`)
	if isDoubleQuoted || isSingleQuoted {
		quote := raw[0]
		end := strings.IndexByte(raw[1:], quote)
		if end == -1 {
			return "", errors.New("unmatched quote")
		}
		after := strings.TrimSpace(raw[1+end+1:])
		if after != "" && !isYAMLComment(after) {
			return "", fmt.Errorf("unexpected trailing content %q", after)
		}

		return raw[1 : 1+end], nil
	}

	val := stripInlineYAMLComment(raw)
	if strings.ContainsAny(val, `"'`) {
		return "", errors.New("unmatched quote")
	}

	return val, nil
}

func stripInlineYAMLComment(raw string) string {
	for i := 0; i < len(raw); i++ {
		isCommentStart := raw[i] == '#' && i > 0 && (raw[i-1] == ' ' || raw[i-1] == '\t')
		if isCommentStart {
			return strings.TrimSpace(raw[:i])
		}
	}

	return strings.TrimSpace(raw)
}

func isYAMLComment(raw string) bool {
	return strings.HasPrefix(raw, "#")
}

func hasLeadingTab(line string) bool {
	for i := 0; i < len(line); i++ {
		if line[i] == '\t' {
			return true
		}
		if line[i] != ' ' {
			return false
		}
	}

	return false
}

func countLeadingSpaces(line string) int {
	count := 0
	for count < len(line) && line[count] == ' ' {
		count++
	}

	return count
}
