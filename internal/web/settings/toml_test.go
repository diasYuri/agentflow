package settings

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failingRuneReader struct {
	err error
}

func (r failingRuneReader) ReadRune() (rune, int, error) {
	return 0, 0, r.err
}

func writeTOMLFile(t *testing.T, dir, body string) string {
	t.Helper()

	path := filepath.Join(dir, SettingsFileName)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write toml: %v", err)
	}
	return path
}

func TestShouldApplyTOMLFileReturnNilWhenFileIsMissing(t *testing.T) {
	cfg := Defaults()
	missingPath := filepath.Join(t.TempDir(), "missing.toml")

	if err := applyTOMLFile(&cfg, missingPath); err != nil {
		t.Fatalf("applyTOMLFile returned error: %v", err)
	}
}

func TestShouldApplyTOMLFileReturnReadErrorWhenPathIsDirectory(t *testing.T) {
	cfg := Defaults()
	dir := t.TempDir()

	if err := applyTOMLFile(&cfg, dir); err == nil {
		t.Fatal("expected read error when path is a directory")
	}
}

func TestShouldApplyTOMLFileReturnParseErrorWhenFileContainsInvalidTOML(t *testing.T) {
	dir := t.TempDir()
	writeTOMLFile(t, dir, "not = toml = at all\n")
	cfg := Defaults()

	if err := applyTOMLFile(&cfg, filepath.Join(dir, SettingsFileName)); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestShouldApplyTOMLFileApplyAllSupportedValuesWhenFileIsValid(t *testing.T) {
	dir := t.TempDir()
	writeTOMLFile(t, dir, strings.Join([]string{
		"# leading comment",
		"",
		"[web]",
		"host = \"0.0.0.0\"",
		"port = 8080",
		"open_browser = false",
		"dev_assets = \"/assets\"",
		"daemon = \"required\"",
		"",
		"[web.auth]",
		"token_override = \"token-1\"",
		"",
		"[paths]",
		"root = \"/work\"",
		"daemon_socket = \"/tmp/socket\"",
		"",
		"[chat_agent]",
		"provider = \"openai\"",
		"model = \"gpt-4\"",
		"timeout = \"45s\"",
		"sandbox = \"workspace-write\"",
		"history_limit = 12",
		"",
		"[chat_agent.providers.openai]",
		"base_url = \"https://api.example.com\"",
		"api_key = \"secret\"",
		"api_key_env = \"API_KEY\"",
		"temperature = 0.7",
		"max_tokens = 256",
		"top_p = 0.8",
		"X-Trace = \"header-value\"",
		"",
		"[slack]",
		"app_token = \"xapp-1\"",
		"bot_token = \"xoxb-1\"",
		"project = \"demo\"",
		"",
	}, "\n"))

	cfg := Defaults()
	if err := applyTOMLFile(&cfg, filepath.Join(dir, SettingsFileName)); err != nil {
		t.Fatalf("applyTOMLFile: %v", err)
	}

	if cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("host=%s", cfg.Server.Host)
	}
	if cfg.Server.Port != 8080 {
		t.Fatalf("port=%d", cfg.Server.Port)
	}
	if cfg.Server.OpenBrowser {
		t.Fatal("open_browser should be false")
	}
	if cfg.Server.DevAssets != "/assets" {
		t.Fatalf("dev_assets=%s", cfg.Server.DevAssets)
	}
	if cfg.Server.Daemon != DaemonRequirementRequired {
		t.Fatalf("daemon=%s", cfg.Server.Daemon)
	}
	if cfg.Auth.TokenOverride != "token-1" {
		t.Fatalf("token_override=%s", cfg.Auth.TokenOverride)
	}
	if cfg.Paths.Root != "/work" {
		t.Fatalf("root=%s", cfg.Paths.Root)
	}
	if cfg.Paths.DaemonSocket != "/tmp/socket" {
		t.Fatalf("daemon_socket=%s", cfg.Paths.DaemonSocket)
	}
	if cfg.ChatAgent.Provider != "openai" {
		t.Fatalf("provider=%s", cfg.ChatAgent.Provider)
	}
	if cfg.ChatAgent.Model != "gpt-4" {
		t.Fatalf("model=%s", cfg.ChatAgent.Model)
	}
	if cfg.ChatAgent.Timeout != "45s" {
		t.Fatalf("timeout=%s", cfg.ChatAgent.Timeout)
	}
	if cfg.ChatAgent.Sandbox != "workspace-write" {
		t.Fatalf("sandbox=%s", cfg.ChatAgent.Sandbox)
	}
	if cfg.ChatAgent.HistoryLimit != 12 {
		t.Fatalf("history_limit=%d", cfg.ChatAgent.HistoryLimit)
	}
	openai, ok := cfg.ChatAgent.Providers["openai"]
	if !ok {
		t.Fatal("missing provider config")
	}
	if openai.BaseURL != "https://api.example.com" {
		t.Fatalf("base_url=%s", openai.BaseURL)
	}
	if openai.APIKey != "secret" {
		t.Fatalf("api_key=%s", openai.APIKey)
	}
	if openai.APIKeyEnv != "API_KEY" {
		t.Fatalf("api_key_env=%s", openai.APIKeyEnv)
	}
	if openai.Temperature != 0.7 {
		t.Fatalf("temperature=%v", openai.Temperature)
	}
	if openai.MaxTokens != 256 {
		t.Fatalf("max_tokens=%d", openai.MaxTokens)
	}
	if openai.TopP != 0.8 {
		t.Fatalf("top_p=%v", openai.TopP)
	}
	if openai.Headers["X-Trace"] != "header-value" {
		t.Fatalf("headers=%v", openai.Headers)
	}
	if cfg.Slack.AppToken != "xapp-1" {
		t.Fatalf("app_token=%s", cfg.Slack.AppToken)
	}
	if cfg.Slack.BotToken != "xoxb-1" {
		t.Fatalf("bot_token=%s", cfg.Slack.BotToken)
	}
	if cfg.Slack.Project != "demo" {
		t.Fatalf("project=%s", cfg.Slack.Project)
	}
}

func TestShouldApplyTOMLReturnErrorWhenWebPortIsInvalid(t *testing.T) {
	cfg := Defaults()
	err := applyTOML(&cfg, map[string]map[string]string{
		"web": {
			"host": "example.com",
			"port": "not-a-number",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "web.port") {
		t.Fatalf("expected web.port error, got %v", err)
	}
}

func TestShouldApplyTOMLReturnErrorWhenOpenBrowserIsInvalid(t *testing.T) {
	cfg := Defaults()
	err := applyTOML(&cfg, map[string]map[string]string{
		"web": {
			"open_browser": "maybe",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "web.open_browser") {
		t.Fatalf("expected web.open_browser error, got %v", err)
	}
}

func TestShouldApplyTOMLIgnoreWhitespaceRootAndBadHistoryLimitWhenValuesAreBlankOrInvalid(t *testing.T) {
	cfg := Settings{
		Paths: Paths{Root: "keep"},
		ChatAgent: ChatAgent{
			HistoryLimit: 99,
		},
	}

	err := applyTOML(&cfg, map[string]map[string]string{
		"paths": {
			"root": "   ",
		},
		"chat_agent": {
			"history_limit": "not-an-int",
		},
		"chat_agent.providers.": {
			"base_url": "ignored",
		},
		"chat_agent.providers.invalid": {
			"temperature": "bad",
			"max_tokens":  "bad",
			"top_p":       "bad",
		},
	})
	if err != nil {
		t.Fatalf("applyTOML: %v", err)
	}

	if cfg.Paths.Root != "keep" {
		t.Fatalf("root=%s", cfg.Paths.Root)
	}
	if cfg.ChatAgent.HistoryLimit != 99 {
		t.Fatalf("history_limit=%d", cfg.ChatAgent.HistoryLimit)
	}
	if _, ok := cfg.ChatAgent.Providers[""]; ok {
		t.Fatal("empty provider name should be skipped")
	}
	if got := cfg.ChatAgent.Providers["invalid"]; got.BaseURL != "" || got.Temperature != 0 || got.MaxTokens != 0 || got.TopP != 0 {
		t.Fatalf("invalid provider should ignore bad numeric values: %+v", got)
	}
}

func TestShouldParseTOMLParseSectionsCommentsAndTopLevelValues(t *testing.T) {
	// parseTOML always reads through strings.NewReader, so the scanner error
	// branch is not externally triggerable without changing production code.
	values, err := parseTOML(strings.Join([]string{
		"# leading comment",
		"",
		"enabled = true",
		"title = \"keep # inside string\"",
		"",
		"[web]",
		"host = \"127.0.0.1\" # trailing comment",
		"port = 38080",
		"dev_assets = \"path # still part of string\"",
		"",
		"[chat_agent.providers.openai]",
		"base_url = \"https://api.example.com\"",
		"",
		"[web]",
		"daemon = \"auto\"",
	}, "\r\n"))
	if err != nil {
		t.Fatalf("parseTOML: %v", err)
	}

	if values[""]["enabled"] != "true" {
		t.Fatalf("enabled=%q", values[""]["enabled"])
	}
	if values[""]["title"] != "keep # inside string" {
		t.Fatalf("title=%q", values[""]["title"])
	}
	if values["web"]["host"] != "127.0.0.1" {
		t.Fatalf("host=%q", values["web"]["host"])
	}
	if values["web"]["port"] != "38080" {
		t.Fatalf("port=%q", values["web"]["port"])
	}
	if values["web"]["dev_assets"] != "path # still part of string" {
		t.Fatalf("dev_assets=%q", values["web"]["dev_assets"])
	}
	if values["web"]["daemon"] != "auto" {
		t.Fatalf("daemon=%q", values["web"]["daemon"])
	}
	if values["chat_agent.providers.openai"]["base_url"] != "https://api.example.com" {
		t.Fatalf("base_url=%q", values["chat_agent.providers.openai"]["base_url"])
	}
}

func TestShouldParseTOMLReturnErrorWhenSectionHeaderIsEmpty(t *testing.T) {
	_, err := parseTOML("[]\n")
	if err == nil || !strings.Contains(err.Error(), "empty section header") {
		t.Fatalf("expected empty section header error, got %v", err)
	}
}

func TestShouldParseTOMLReturnErrorWhenLineHasNoAssignment(t *testing.T) {
	_, err := parseTOML("[web]\nnot an assignment\n")
	if err == nil || !strings.Contains(err.Error(), "expected key = value") {
		t.Fatalf("expected assignment error, got %v", err)
	}
}

func TestShouldParseTOMLReturnErrorWhenValueIsUnsupported(t *testing.T) {
	_, err := parseTOML("value = [1,2]\n")
	if err == nil || !strings.Contains(err.Error(), "unsupported value") {
		t.Fatalf("expected unsupported value error, got %v", err)
	}
}

func TestShouldParseTOMLValueHandleSupportedAndUnsupportedForms(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr string
	}{
		{name: "missing value", raw: "", wantErr: "missing value"},
		{name: "true", raw: "true", want: "true"},
		{name: "false", raw: "false", want: "false"},
		{name: "integer", raw: "123", want: "123"},
		{name: "float", raw: "1.25", want: "1.25"},
		{name: "quoted string", raw: "\"a\\n\\t\\r\\\\\\\"b\"", want: "a\n\t\r\\\"b"},
		{name: "unterminated string", raw: "\"abc", wantErr: "unterminated string"},
		{name: "dangling escape", raw: "\"" + "abc\\" + "\"", wantErr: "dangling escape"},
		{name: "unsupported escape", raw: "\"abc\\x\"", wantErr: "unsupported escape"},
		{name: "unsupported value", raw: "bareword", wantErr: "unsupported value"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseTOMLValue(tt.raw)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected %q error, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseTOMLValue(%q): %v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestShouldUnquoteTOMLStringHandleEscapesAndErrors(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr string
	}{
		{name: "plain text", input: "plain", want: "plain"},
		{name: "backslash", input: `a\\b`, want: `a\b`},
		{name: "quote", input: `a\"b`, want: `a"b`},
		{name: "newline", input: `a\nb`, want: "a\nb"},
		{name: "tab", input: `a\tb`, want: "a\tb"},
		{name: "carriage return", input: `a\rb`, want: "a\rb"},
		{name: "dangling escape", input: `a\`, wantErr: "dangling escape"},
		{name: "unsupported escape", input: `a\x`, wantErr: "unsupported escape"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := unquoteTOMLString(tt.input)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected %q error, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unquoteTOMLString(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestShouldParseBoolHandleAllAcceptedForms(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    bool
		wantErr bool
	}{
		{name: "true", input: "true", want: true},
		{name: "numeric true", input: "1", want: true},
		{name: "yes", input: "yes", want: true},
		{name: "on", input: "on", want: true},
		{name: "false", input: "false", want: false},
		{name: "numeric false", input: "0", want: false},
		{name: "no", input: "no", want: false},
		{name: "off", input: "off", want: false},
		{name: "mixed case and whitespace", input: "  TrUe  ", want: true},
		{name: "invalid", input: "sometimes", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseBool(tt.input)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "not a boolean") {
					t.Fatalf("expected boolean error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseBool(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("got %v want %v", got, tt.want)
			}
		})
	}
}

func TestShouldLineScannerReturnLinesAndErrors(t *testing.T) {
	t.Run("empty input returns EOF", func(t *testing.T) {
		scanner := newLineScanner(strings.NewReader(""))
		line, err := scanner.next()
		if !errors.Is(err, io.EOF) {
			t.Fatalf("expected io.EOF, got %v", err)
		}
		if line != "" {
			t.Fatalf("line=%q", line)
		}
	})

	t.Run("lines are returned without carriage returns", func(t *testing.T) {
		scanner := newLineScanner(strings.NewReader("first\r\nsecond\rthird"))

		line, err := scanner.next()
		if err != nil {
			t.Fatalf("first line: %v", err)
		}
		if line != "first" {
			t.Fatalf("first line=%q", line)
		}

		line, err = scanner.next()
		if err != nil {
			t.Fatalf("second line: %v", err)
		}
		if line != "secondthird" {
			t.Fatalf("second line=%q", line)
		}
	})

	t.Run("last line is returned at EOF", func(t *testing.T) {
		scanner := newLineScanner(strings.NewReader("final line"))
		line, err := scanner.next()
		if err != nil {
			t.Fatalf("next returned error: %v", err)
		}
		if line != "final line" {
			t.Fatalf("line=%q", line)
		}
	})

	t.Run("reader errors are returned directly", func(t *testing.T) {
		scanner := newLineScanner(failingRuneReader{err: io.ErrUnexpectedEOF})
		line, err := scanner.next()
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("expected io.ErrUnexpectedEOF, got %v", err)
		}
		if line != "" {
			t.Fatalf("line=%q", line)
		}
	})
}
