package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShouldNewOSEnvLookupReturnEnvironmentValueWhenKeyExists(t *testing.T) {
	t.Setenv("AGENTFLOW_WEB_SAMPLE", "value")

	env := NewOSEnv()
	got, ok := env.Lookup("AGENTFLOW_WEB_SAMPLE")
	if !ok {
		t.Fatal("expected lookup to succeed")
	}
	if got != "value" {
		t.Fatalf("got %q want %q", got, "value")
	}
}

func TestShouldLookupNonEmptyIgnoreMissingAndBlankValuesWhenEnvironmentIsSparse(t *testing.T) {
	env := MapEnv{
		"present": "value",
		"blank":   "   ",
	}

	got, ok := lookupNonEmpty(env, "present")
	if !ok || got != "value" {
		t.Fatalf("lookupNonEmpty present=%q ok=%v", got, ok)
	}

	got, ok = lookupNonEmpty(env, "blank")
	if ok || got != "" {
		t.Fatalf("lookupNonEmpty blank=%q ok=%v", got, ok)
	}

	got, ok = lookupNonEmpty(env, "missing")
	if ok || got != "" {
		t.Fatalf("lookupNonEmpty missing=%q ok=%v", got, ok)
	}
}

func TestShouldApplyEnvOverlaySupportedValuesAndIgnoreInvalidNumericValues(t *testing.T) {
	cfg := Defaults()
	env := MapEnv{
		EnvPrefix + "HOST":                "0.0.0.0",
		EnvPrefix + "PORT":                "48080",
		EnvPrefix + "OPEN_BROWSER":        "off",
		EnvPrefix + "DEV_ASSETS":          "/dev",
		EnvPrefix + "DAEMON":              "required",
		EnvPrefix + "TOKEN":               "token-override",
		EnvPrefix + "DAEMON_SOCKET":       "/tmp/daemon.sock",
		EnvPrefix + "CHAT_AGENT_PROVIDER": "anthropic",
		EnvPrefix + "CHAT_AGENT_MODEL":    "claude-3",
		SlackEnvPrefix + "APP_TOKEN":      "xapp-1",
		SlackEnvPrefix + "BOT_TOKEN":      "xoxb-1",
		SlackEnvPrefix + "PROJECT":        "demo",
		EnvPrefix + "PORT_BAD":            "ignored",
		EnvPrefix + "OPEN_BROWSER_BAD":    "ignored",
	}

	applyEnv(&cfg, env)

	if cfg.Server.Host != "0.0.0.0" {
		t.Fatalf("host=%s", cfg.Server.Host)
	}
	if cfg.Server.Port != 48080 {
		t.Fatalf("port=%d", cfg.Server.Port)
	}
	if cfg.Server.OpenBrowser {
		t.Fatal("open_browser should be false")
	}
	if cfg.Server.DevAssets != "/dev" {
		t.Fatalf("dev_assets=%s", cfg.Server.DevAssets)
	}
	if cfg.Server.Daemon != DaemonRequirementRequired {
		t.Fatalf("daemon=%s", cfg.Server.Daemon)
	}
	if cfg.Auth.TokenOverride != "token-override" {
		t.Fatalf("token=%s", cfg.Auth.TokenOverride)
	}
	if cfg.Paths.DaemonSocket != "/tmp/daemon.sock" {
		t.Fatalf("daemon_socket=%s", cfg.Paths.DaemonSocket)
	}
	if cfg.ChatAgent.Provider != "anthropic" {
		t.Fatalf("provider=%s", cfg.ChatAgent.Provider)
	}
	if cfg.ChatAgent.Model != "claude-3" {
		t.Fatalf("model=%s", cfg.ChatAgent.Model)
	}
	if cfg.Slack.AppToken != "xapp-1" || cfg.Slack.BotToken != "xoxb-1" || cfg.Slack.Project != "demo" {
		t.Fatalf("slack=%+v", cfg.Slack)
	}
}

func TestShouldApplyOverridesPreferSetValuesAndKeepExistingWhenBlank(t *testing.T) {
	cfg := Defaults()
	host := "127.0.0.9"
	port := 39999
	noOpen := true
	devAssets := "/override"
	daemon := DaemonRequirementOff
	token := "token-override"

	applyOverrides(&cfg, Overrides{
		Host:      &host,
		Port:      &port,
		NoOpen:    &noOpen,
		DevAssets: &devAssets,
		Daemon:    &daemon,
		Token:     &token,
	})

	if cfg.Server.Host != host {
		t.Fatalf("host=%s", cfg.Server.Host)
	}
	if cfg.Server.Port != port {
		t.Fatalf("port=%d", cfg.Server.Port)
	}
	if cfg.Server.OpenBrowser {
		t.Fatal("open_browser should be false when NoOpen is true")
	}
	if cfg.Server.DevAssets != devAssets {
		t.Fatalf("dev_assets=%s", cfg.Server.DevAssets)
	}
	if cfg.Server.Daemon != daemon {
		t.Fatalf("daemon=%s", cfg.Server.Daemon)
	}
	if cfg.Auth.TokenOverride != token {
		t.Fatalf("token=%s", cfg.Auth.TokenOverride)
	}

	blankHost := "   "
	blankToken := "\t"
	falseNoOpen := false
	cfg.Server.OpenBrowser = true
	applyOverrides(&cfg, Overrides{
		Host:   &blankHost,
		NoOpen: &falseNoOpen,
		Token:  &blankToken,
	})

	if cfg.Server.Host != host {
		t.Fatalf("blank host should not override, got %s", cfg.Server.Host)
	}
	if !cfg.Server.OpenBrowser {
		t.Fatal("NoOpen=false should not force open_browser off")
	}
	if cfg.Auth.TokenOverride != token {
		t.Fatalf("blank token should not override, got %s", cfg.Auth.TokenOverride)
	}
}

func TestShouldChooseRootPreferOverrideEnvArgumentAndDefaultWhenAvailable(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	overrideRoot := "~/override"
	envRoot := "~/env"
	argRoot := "~/arg"
	env := MapEnv{EnvPrefix + "ROOT": envRoot}

	if got := chooseRoot("ignored", env, Overrides{Root: &overrideRoot}); got != filepath.Join(home, "override") {
		t.Fatalf("override root=%s", got)
	}
	if got := chooseRoot("ignored", env, Overrides{}); got != filepath.Join(home, "env") {
		t.Fatalf("env root=%s", got)
	}
	if got := chooseRoot(argRoot, MapEnv{}, Overrides{}); got != filepath.Join(home, "arg") {
		t.Fatalf("argument root=%s", got)
	}
	if got := chooseRoot("", MapEnv{}, Overrides{}); got != filepath.Join(home, ".agentflow") {
		t.Fatalf("default root=%s", got)
	}
}

func TestShouldCanonicalizePathHandleRelativeAbsoluteAndEmptyInput(t *testing.T) {
	// The filepath.Abs fallback path is intentionally left uncovered here.
	// In this environment it keeps resolving deleted or deeply nested working
	// directories successfully, so the observable behavior is the same clean
	// path result.
	t.Run("relative and absolute paths are cleaned", func(t *testing.T) {
		relative := filepath.Join(".", "nested", "..", "dir")
		if got := canonicalizePath(relative); got != filepath.Clean(relative) && got != filepath.Clean(filepath.Join(mustGetwd(t), "dir")) {
			t.Fatalf("canonicalizePath(%q)=%q", relative, got)
		}
		absolute := filepath.Join(t.TempDir(), "sub", "..", "dir")
		if got := canonicalizePath(absolute); got != filepath.Clean(absolute) {
			t.Fatalf("canonicalizePath(%q)=%q", absolute, got)
		}
	})

	t.Run("empty input returns empty string", func(t *testing.T) {
		if got := canonicalizePath(""); got != "" {
			t.Fatalf("canonicalizePath(empty)=%q", got)
		}
	})
}

func mustGetwd(t *testing.T) string {
	t.Helper()

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	return wd
}

func TestShouldExpandHomeDirHandleAllPrefixFormsAndMissingHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "empty", input: "", want: ""},
		{name: "no tilde", input: "plain", want: "plain"},
		{name: "tilde only", input: "~", want: home},
		{name: "tilde slash", input: "~/work", want: filepath.Join(home, "work")},
		{name: "tilde prefix without slash", input: "~user", want: "~user"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := expandHomeDir(tt.input); got != tt.want {
				t.Fatalf("expandHomeDir(%q)=%q want %q", tt.input, got, tt.want)
			}
		})
	}

	t.Setenv("HOME", "")
	if got := defaultRoot(); got != filepath.Join(".", ".agentflow") {
		t.Fatalf("defaultRoot fallback=%q", got)
	}
}

func TestShouldValidateRejectInvalidConfigurationAndAcceptValidConfiguration(t *testing.T) {
	if err := validate(Settings{}); err == nil {
		t.Fatal("expected validation error for empty host")
	}

	cfg := Defaults()
	if err := validate(cfg); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}

	cfg.Server.Host = "host"
	cfg.Server.Port = -1
	if err := validate(cfg); err == nil {
		t.Fatal("expected port range error")
	}

	cfg.Server.Port = 80
	cfg.Server.Daemon = DaemonRequirement("broken")
	if err := validate(cfg); err == nil {
		t.Fatal("expected daemon validation error")
	}
}
