package main

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/df3l0p/rnes/internal/harness"
)

func TestValidateRejectsSandboxOnlyFlagsWithoutSandbox(t *testing.T) {
	for _, cfg := range []cliConfig{{image: "x"}, {build: true}, {allowPublic: true}, {allowPrivate: true}, {noInspect: true}, {noKeychain: true}} {
		if err := cfg.validate(); err == nil {
			t.Errorf("validate(%+v) = nil, want an error", cfg)
		}
	}
	for _, cfg := range []cliConfig{{}, {sandbox: true}, {sandboxUpdate: true}, {sandbox: true, image: "x", build: true, allowPublic: true, allowPrivate: true, noInspect: true, noKeychain: true}} {
		if err := cfg.validate(); err != nil {
			t.Errorf("validate(%+v) = %v, want nil", cfg, err)
		}
	}
}

func TestValidateWorktreeNeedsANameAndIsNotForSandboxUpdate(t *testing.T) {
	if err := (cliConfig{worktreeSet: true}).validate(); err == nil || !strings.Contains(err.Error(), "-worktree") {
		t.Errorf("validate(-worktree with no name) = %v, want an error naming -worktree", err)
	}
	if err := (cliConfig{worktree: "feature", worktreeSet: true}).validate(); err != nil {
		t.Errorf("validate(-worktree feature) = %v", err)
	}
	if err := (cliConfig{worktree: "feature", worktreeSet: true, sandboxUpdate: true}).validate(); err == nil || !strings.Contains(err.Error(), "-sandbox-update") {
		t.Errorf("validate(-worktree with -sandbox-update) = %v, want a conflict", err)
	}
}

func TestParseFlagsAcceptsWorktreeAndDocumentsIt(t *testing.T) {
	oldFlags, oldArgs, oldUsage := flag.CommandLine, os.Args, flag.Usage
	t.Cleanup(func() { flag.CommandLine, os.Args, flag.Usage = oldFlags, oldArgs, oldUsage })
	flag.CommandLine = flag.NewFlagSet("rnes", flag.ContinueOnError)
	os.Args = []string{"rnes", "-worktree", "feature"}

	cfg, err := parseFlags()
	if err != nil {
		t.Fatalf("parseFlags: %v", err)
	}
	if cfg.worktree != "feature" || !cfg.worktreeSet {
		t.Errorf("worktree = %q (set=%v), want feature (set=true)", cfg.worktree, cfg.worktreeSet)
	}
	var buf bytes.Buffer
	usage(&buf)
	for _, want := range []string{"-worktree", ".worktree/<name>", "-sandbox"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("usage is missing %q:\n%s", want, buf.String())
		}
	}
}

// TestSandboxUpdateImpliesSandboxAndBuild checks that -sandbox-update turns
// into a from-scratch sandbox rebuild, so prepare runs and validate passes
// for the sandbox-only flags given alongside it.
func TestSandboxUpdateImpliesSandboxAndBuild(t *testing.T) {
	c := cliConfig{sandboxUpdate: true, image: "x"}
	c.applyImplications()
	if !c.sandbox || !c.build {
		t.Fatalf("applyImplications = sandbox=%v build=%v, want both true", c.sandbox, c.build)
	}
	if err := c.validate(); err != nil {
		t.Errorf("validate(%+v) = %v, want nil", c, err)
	}
	c2 := cliConfig{}
	c2.applyImplications()
	if c2.sandbox || c2.build {
		t.Errorf("applyImplications without -sandbox-update = sandbox=%v build=%v, want both false", c2.sandbox, c2.build)
	}
}

// fakeBinder is a harness that picks its own listen address.
type fakeBinder struct {
	harness.Harness
	host string
	err  error
}

func (f fakeBinder) BindHost() (string, error) { return f.host, f.err }

func TestListenHost(t *testing.T) {
	var plain harness.Harness // doesn't implement BindHoster
	tests := []struct {
		name    string
		h       harness.Harness
		host    string
		hostSet bool
		want    string
		wantErr bool
	}{
		{"explicit default host is not narrowed", fakeBinder{host: "172.17.0.1"}, defaultHost, true, defaultHost, false},
		{"host harness keeps the default", plain, defaultHost, false, defaultHost, false},
		{"container harness narrows the default", fakeBinder{host: "172.17.0.1"}, defaultHost, false, "172.17.0.1", false},
		{"container harness error is returned", fakeBinder{err: errors.New("boom")}, defaultHost, false, "", true},
		{"explicit host wins over the harness", fakeBinder{host: "172.17.0.1"}, "192.168.1.5", true, "192.168.1.5", false},
		{"explicit wildcard is honoured", fakeBinder{host: "172.17.0.1"}, "0.0.0.0", true, "0.0.0.0", false},
	}
	for _, tt := range tests {
		got, err := listenHost(tt.h, tt.host, tt.hostSet)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("%s: listenHost = (%q, %v), want (%q, err=%v)", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestGitHubTokenFromEnvReadsAndUnsets(t *testing.T) {
	t.Setenv("RNES_GITHUB_TOKEN", "github_pat_x")
	if got := githubTokenFromEnv(); got != "github_pat_x" {
		t.Fatalf("token = %q", got)
	}
	if v, ok := os.LookupEnv("RNES_GITHUB_TOKEN"); ok {
		t.Errorf("RNES_GITHUB_TOKEN is still set (%q): child processes would inherit it", v)
	}
}

func TestValidateRejectsAGitHubTokenWithNoInspect(t *testing.T) {
	c := cliConfig{sandbox: true, noInspect: true, githubToken: "github_pat_x"}
	if err := c.validate(); err == nil || !strings.Contains(err.Error(), "-no-inspect") {
		t.Errorf("err = %v, want one naming -no-inspect", err)
	}
}

func TestValidateRejectsAnUnusableGitHubToken(t *testing.T) {
	c := cliConfig{sandbox: true, githubToken: "github_pat_x\n"}
	err := c.validate()
	if err == nil || !strings.Contains(err.Error(), "RNES_GITHUB_TOKEN") || strings.Contains(err.Error(), "github_pat_x") {
		t.Errorf("err = %v, want one naming RNES_GITHUB_TOKEN and not echoing it", err)
	}
}

func TestValidateAcceptsAGitHubTokenWithSandbox(t *testing.T) {
	if err := (cliConfig{sandbox: true, githubToken: "github_pat_x"}).validate(); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestUsageDocumentsTheGitHubTokenAndTheGhShortcut(t *testing.T) {
	var buf bytes.Buffer
	usage(&buf)
	for _, want := range []string{"Environment:", "RNES_GITHUB_TOKEN", "fine-grained", "export RNES_GITHUB_TOKEN=$(gh auth token)", "RNES_OPENROUTER_API_KEY", "RNES_MISTRAL_API_KEY", "export RNES_OPENROUTER_API_KEY=$(cat ~/.local/share/opencode/auth.json | jq -c -r '.openrouter.key')", "export RNES_MISTRAL_API_KEY=$(cat ~/.local/share/opencode/auth.json | jq -c -r '.mistral.key')", "export RNES_MISTRAL_API_KEY=$(security find-generic-password -s ai.mistral.vibe -a MISTRAL_API_KEY -w)", "https://chat.mistral.ai/code/extensions", "-sandbox"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("usage is missing %q:\n%s", want, buf.String())
		}
	}
}

func TestTokenWarningFlagsAnythingButAFineGrainedToken(t *testing.T) {
	for _, tok := range []string{"ghp_abc", "gho_abc", "ghu_abc", "ghs_abc", "v1.0123456789abcdef"} {
		if tokenWarning(tok) == "" {
			t.Errorf("tokenWarning(%q) is empty, want a warning", tok)
		}
	}
	if w := tokenWarning("github_pat_abc"); w != "" {
		t.Errorf("tokenWarning(fine-grained) = %q, want none", w)
	}
}

// TestSessionCredentialIsKeptOnlyForASession checks that a credential is
// dropped when no session will use it: without -sandbox, and with
// -sandbox-update, which exits before one starts.
func TestSessionCredentialIsKeptOnlyForASession(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  cliConfig
		want string
	}{
		{"no sandbox", cliConfig{}, ""},
		{"sandbox", cliConfig{sandbox: true}, "tok"},
		{"sandbox-update", cliConfig{sandbox: true, sandboxUpdate: true}, ""},
	} {
		if got := tc.cfg.sessionCredential("RNES_X", "tok"); got != tc.want {
			t.Errorf("%s: credential = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOpenRouterKeyFromEnvReadsAndUnsets(t *testing.T) {
	t.Setenv("RNES_OPENROUTER_API_KEY", "sk-or-x")
	if got := openRouterKeyFromEnv(); got != "sk-or-x" {
		t.Errorf("got %q", got)
	}
	if v, ok := os.LookupEnv("RNES_OPENROUTER_API_KEY"); ok {
		t.Errorf("RNES_OPENROUTER_API_KEY is still set (%q): child processes would inherit it", v)
	}
}

func TestValidateRejectsAnOpenRouterKeyWithNoInspect(t *testing.T) {
	err := cliConfig{sandbox: true, harness: "opencode", noInspect: true, openrouterKey: "sk-or-x"}.validate()
	if err == nil || !strings.Contains(err.Error(), "RNES_OPENROUTER_API_KEY") {
		t.Errorf("err = %v", err)
	}
}

func TestMistralKeyFromEnvReadsAndUnsets(t *testing.T) {
	t.Setenv("RNES_MISTRAL_API_KEY", "mis-x")
	if got := mistralKeyFromEnv(); got != "mis-x" {
		t.Errorf("got %q", got)
	}
	if v, ok := os.LookupEnv("RNES_MISTRAL_API_KEY"); ok {
		t.Errorf("RNES_MISTRAL_API_KEY is still set (%q): child processes would inherit it", v)
	}
}

func TestMistralKeyForSessionPrefersTheEnvironment(t *testing.T) {
	read := func() string {
		t.Error("the keychain was read even though RNES_MISTRAL_API_KEY was set")
		return "kc-x"
	}
	got, fromKeychain := (cliConfig{sandbox: true, harness: "vibe"}).mistralKeyForSession("mis-x", read)
	if got != "mis-x" || fromKeychain {
		t.Errorf("mistralKeyForSession = (%q, %v), want (\"mis-x\", false)", got, fromKeychain)
	}
}

func TestMistralKeyForSessionReadsTheKeychainOnlyForASandboxedVibeSession(t *testing.T) {
	read := func() string { return "kc-x" }
	for _, tc := range []struct {
		name string
		cfg  cliConfig
		want string
	}{
		{"sandboxed vibe", cliConfig{sandbox: true, harness: "vibe"}, "kc-x"},
		{"host vibe", cliConfig{harness: "vibe"}, ""},
		{"opencode", cliConfig{sandbox: true, harness: "opencode"}, ""},
		{"agy", cliConfig{sandbox: true, harness: "agy"}, ""},
		{"-no-keychain", cliConfig{sandbox: true, harness: "vibe", noKeychain: true}, ""},
		{"-no-inspect", cliConfig{sandbox: true, harness: "vibe", noInspect: true}, ""},
		{"-generate-policy", cliConfig{sandbox: true, harness: "vibe", generatePolicy: true}, ""},
		{"-sandbox-update", cliConfig{sandbox: true, harness: "vibe", sandboxUpdate: true}, ""},
	} {
		got, fromKeychain := tc.cfg.mistralKeyForSession("", read)
		if got != tc.want {
			t.Errorf("%s: mistralKeyForSession = %q, want %q", tc.name, got, tc.want)
		}
		if fromKeychain != (tc.want != "") {
			t.Errorf("%s: fromKeychain = %v, want %v", tc.name, fromKeychain, tc.want != "")
		}
	}
}

func TestMistralKeyForSessionIgnoresAnUnsignedInKeychain(t *testing.T) {
	got, fromKeychain := (cliConfig{sandbox: true, harness: "vibe"}).mistralKeyForSession("", func() string { return "" })
	if got != "" || fromKeychain {
		t.Errorf("mistralKeyForSession = (%q, %v), want (\"\", false)", got, fromKeychain)
	}
}

func TestValidateRejectsAMistralKeyWithNoInspect(t *testing.T) {
	err := cliConfig{sandbox: true, noInspect: true, mistralKey: "mis-x"}.validate()
	if err == nil || !strings.Contains(err.Error(), "RNES_MISTRAL_API_KEY") {
		t.Errorf("err = %v", err)
	}
}

func TestValidateRejectsAnUnusableMistralKey(t *testing.T) {
	err := cliConfig{sandbox: true, mistralKey: "mis-x\n"}.validate()
	if err == nil || !strings.Contains(err.Error(), "RNES_MISTRAL_API_KEY") || strings.Contains(err.Error(), "mis-x") {
		t.Errorf("err = %v, want one naming RNES_MISTRAL_API_KEY and not echoing it", err)
	}
}

func TestValidateRejectsAnUnusableOpenRouterKey(t *testing.T) {
	err := cliConfig{sandbox: true, harness: "opencode", openrouterKey: "sk-or-x\n"}.validate()
	if err == nil || !strings.Contains(err.Error(), "RNES_OPENROUTER_API_KEY") || strings.Contains(err.Error(), "sk-or-x") {
		t.Errorf("err = %v, want one naming RNES_OPENROUTER_API_KEY and not echoing it", err)
	}
}

func TestValidateIgnoresTheOpenRouterKeyForAHarnessWithoutOne(t *testing.T) {
	// agy and vibe have no OpenRouter provider, so even an unusable key or one
	// combined with -no-inspect must not block the session (it is dropped with
	// a note at startup).
	for _, cfg := range []cliConfig{
		{sandbox: true, harness: "agy", openrouterKey: "sk-or-x"},
		{sandbox: true, harness: "agy", noInspect: true, openrouterKey: "sk-or-x"},
		{sandbox: true, harness: "agy", openrouterKey: "sk-or-x\n"},
		{sandbox: true, harness: "vibe", openrouterKey: "sk-or-x"},
		{sandbox: true, harness: "vibe", noInspect: true, openrouterKey: "sk-or-x"},
		{sandbox: true, harness: "vibe", openrouterKey: "sk-or-x\n"},
	} {
		if err := cfg.validate(); err != nil {
			t.Errorf("validate(%+v) = %v, want nil", cfg, err)
		}
	}
	// A model-server harness still validates it.
	if err := (cliConfig{sandbox: true, harness: "opencode", noInspect: true, openrouterKey: "sk-or-x"}).validate(); err == nil {
		t.Error("opencode with -no-inspect and an OpenRouter key must still be rejected")
	}
	// The same holds for the Mistral key.
	for _, cfg := range []cliConfig{
		{sandbox: true, harness: "agy", mistralKey: "mis-x"},
		{sandbox: true, harness: "agy", noInspect: true, mistralKey: "mis-x"},
		{sandbox: true, harness: "agy", mistralKey: "mis-x\n"},
	} {
		if err := cfg.validate(); err != nil {
			t.Errorf("validate(%+v) = %v, want nil", cfg, err)
		}
	}
	if err := (cliConfig{sandbox: true, harness: "opencode", noInspect: true, mistralKey: "mis-x"}).validate(); err == nil {
		t.Error("opencode with -no-inspect and a Mistral key must still be rejected")
	}
}

func TestActiveProvidersListsOnlyTheSetOnes(t *testing.T) {
	if got := activeProviders(cliConfig{}); len(got) != 0 {
		t.Errorf("none set: %v", got)
	}
	got := activeProviders(cliConfig{githubToken: "a", openrouterKey: "b"})
	if strings.Join(got, ",") != "github,openrouter" {
		t.Errorf("both set: %v", got)
	}
	got = activeProviders(cliConfig{mistralKey: "c"})
	if strings.Join(got, ",") != "mistral" {
		t.Errorf("mistral set: %v", got)
	}
}

func TestUsageDocumentsTheCloudKeys(t *testing.T) {
	var buf bytes.Buffer
	usage(&buf)
	for _, want := range []string{"RNES_OPENROUTER_API_KEY", "RNES_MISTRAL_API_KEY", "credit limit", "-sandbox", "-no-keychain", "Keychain"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("usage is missing %q:\n%s", want, buf.String())
		}
	}
}

func TestValidateRequiresSandboxForSkillFlags(t *testing.T) {
	for _, cfg := range []cliConfig{{skills: stringList{"foo"}}, {skillsDirs: stringList{"/x"}}} {
		err := cfg.validate()
		if err == nil || !strings.Contains(err.Error(), "-skill") || !strings.Contains(err.Error(), "require -sandbox") {
			t.Errorf("validate(%+v) = %v, want a requires -sandbox error naming -skill", cfg, err)
		}
	}
	if err := (cliConfig{sandbox: true, skills: stringList{"foo"}, skillsDirs: stringList{"/x"}}).validate(); err != nil {
		t.Errorf("with -sandbox: %v", err)
	}
}

func TestSandboxUpdateDropsTheSkillFlags(t *testing.T) {
	c := cliConfig{sandboxUpdate: true, skills: stringList{"foo"}, skillsDirs: stringList{"/x"}}
	c.applyImplications()
	c.dropSkillsForUpdate()
	if len(c.skills) != 0 || len(c.skillsDirs) != 0 {
		t.Errorf("skills = %v, dirs = %v; want both dropped", c.skills, c.skillsDirs)
	}
	if err := c.validate(); err != nil {
		t.Errorf("validate = %v", err)
	}
	kept := cliConfig{sandbox: true, skills: stringList{"foo"}}
	kept.dropSkillsForUpdate()
	if len(kept.skills) != 1 {
		t.Errorf("a session's -skill was dropped: %v", kept.skills)
	}
}

func TestSkillFlagsAreRepeatable(t *testing.T) {
	var l stringList
	for _, v := range []string{"a", "all", "~/b"} {
		if err := l.Set(v); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(l, " ") != "a all ~/b" {
		t.Errorf("l = %v", l)
	}
}

func TestResolveSkillsAttachesNothingWithoutFlags(t *testing.T) {
	var buf bytes.Buffer
	// A home that doesn't exist would make any lookup fail: none must happen.
	got, err := resolveSkills(cliConfig{sandbox: true}, "/nonexistent-home", "/nonexistent-cwd", &buf)
	if err != nil || got != nil || buf.Len() != 0 {
		t.Errorf("got %v, %v, output %q", got, err, buf.String())
	}
}

func TestResolveSkillsPrintsWarningsAndResolves(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	for _, d := range []string{
		filepath.Join(home, ".config", "opencode", "skills", "foo"),
		filepath.Join(home, ".claude", "skills", "foo"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: foo\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if _, err := resolveSkills(cliConfig{sandbox: true, skills: stringList{"foo"}}, home, cwd, &buf); err == nil {
		t.Errorf("an ambiguous -skill must fail")
	}
	got, err := resolveSkills(cliConfig{sandbox: true, skills: stringList{"all"}}, home, cwd, &buf)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	if !strings.Contains(buf.String(), "rnes: warning:") || !strings.Contains(buf.String(), "shadowing") {
		t.Errorf("output = %q", buf.String())
	}

	buf.Reset()
	if _, err := resolveSkills(cliConfig{sandbox: true, skillsDirs: stringList{filepath.Join(home, "absent")}}, home, cwd, &buf); err == nil {
		t.Errorf("a missing -skills-dir must fail")
	}
	if _, err := resolveSkills(cliConfig{sandbox: true, skillsDirs: stringList{home}}, home, cwd, &buf); err != nil || !strings.Contains(buf.String(), "nothing is attached") {
		t.Errorf("-skills-dir alone: %v, output %q", err, buf.String())
	}
}

func TestValidateRejectsGeneratePolicyWithSandboxUpdate(t *testing.T) {
	if err := (cliConfig{generatePolicy: true}).validate(); err != nil {
		t.Errorf("generatePolicy alone: %v", err)
	}
	if err := (cliConfig{generatePolicy: true, sandboxUpdate: true, sandbox: true, build: true}).validate(); err == nil {
		t.Error("expected validate error when combining -generate-policy and -sandbox-update")
	}
	if got := (cliConfig{generatePolicy: true}).sessionCredential("RNES_GITHUB_TOKEN", "github_pat_x"); got != "" {
		t.Errorf("sessionCredential with -generate-policy = %q, want empty", got)
	}
}

func TestResolvePolicyHandlesHostAndSandbox(t *testing.T) {
	// Without .rnes/policy.yaml: sandbox returns nil policy and does not create .rnes.
	cwd := t.TempDir()
	var buf bytes.Buffer
	cfg := cliConfig{sandbox: true, githubToken: "github_pat_x"}
	raw, err := resolvePolicy(cfg, cwd, &buf)
	if err != nil || raw != nil || buf.Len() != 0 {
		t.Fatalf("no policy file = (raw=%v, err=%v, out=%q)", raw, err, buf.String())
	}
	if _, err := os.Lstat(filepath.Join(cwd, ".rnes")); !os.IsNotExist(err) {
		t.Fatalf("sandbox must not create .rnes, got err=%v", err)
	}

	// Generated starter policy prints active hosts.
	if _, err := harness.GeneratePolicy(cwd); err != nil {
		t.Fatal(err)
	}
	raw, err = resolvePolicy(cfg, cwd, &buf)
	if err != nil || raw == nil {
		t.Fatalf("generated policy = (rawNil=%v, err=%v)", raw == nil, err)
	}
	if !strings.Contains(buf.String(), "rnes: sandbox policy (.rnes/policy.yaml):") {
		t.Errorf("startup output missing policy line: %q", buf.String())
	}

	// Host mode (no -sandbox) prints a note and leaves .rnes untouched.
	buf.Reset()
	raw, err = resolvePolicy(cliConfig{}, cwd, &buf)
	if err != nil || raw != nil || !strings.Contains(buf.String(), "ignored without -sandbox") {
		t.Errorf("host mode with policy file = (raw=%v, err=%v, out=%q)", raw, err, buf.String())
	}

	// Custom policy prints only the configured hosts (the proxy blocks any
	// omitted provider hosts on its own, without per-provider checks in rnes).
	buf.Reset()
	const pypiPolicy = "policy: v1\nmode: allowlist\nhosts: {\"pypi.org:443\": {}}\n"
	if err := os.WriteFile(filepath.Join(cwd, ".rnes", "policy.yaml"), []byte(pypiPolicy), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err = resolvePolicy(cfg, cwd, &buf)
	if err != nil || string(raw) != pypiPolicy {
		t.Fatalf("pypi policy = (%q, %v)", raw, err)
	}
	if !strings.Contains(buf.String(), "pypi.org:443") || strings.Contains(buf.String(), "warning:") {
		t.Errorf("output = %q", buf.String())
	}

	// Empty policy prints "none (model server only)".
	buf.Reset()
	if err := os.WriteFile(filepath.Join(cwd, ".rnes", "policy.yaml"), []byte("# model server only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err = resolvePolicy(cliConfig{sandbox: true}, cwd, &buf)
	if err != nil || raw == nil || !strings.Contains(buf.String(), "none (model server only)") {
		t.Errorf("empty policy = (rawNil=%v, err=%v, out=%q)", raw == nil, err, buf.String())
	}

	// A cloud harness has no model server to add, so the empty-policy line
	// describes its own endpoints instead.
	buf.Reset()
	if _, err := resolvePolicy(cliConfig{sandbox: true, harness: "agy"}, cwd, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "none (harness endpoints only)") {
		t.Errorf("empty agy policy line = %q, want none (harness endpoints only)", buf.String())
	}

	// no-inspect entries are marked in the startup line.
	buf.Reset()
	if err := os.WriteFile(filepath.Join(cwd, ".rnes", "policy.yaml"), []byte("policy: v1\nmode: allowlist\nhosts: {\"example.com:443\": {no-inspect: true}, \"github.com:443\": {}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePolicy(cliConfig{sandbox: true}, cwd, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "example.com:443 (no-inspect)") || !strings.Contains(buf.String(), "github.com:443") {
		t.Errorf("startup line = %q, want example.com:443 (no-inspect) and plain github.com:443", buf.String())
	}

	// private entries are accepted from policy.yaml and marked in the startup line.
	buf.Reset()
	if err := os.WriteFile(filepath.Join(cwd, ".rnes", "policy.yaml"), []byte("policy: v1\nmode: allowlist\nhosts: {\"host.docker.internal:5432\": {private: true}, \"pypi.org:443\": {}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePolicy(cliConfig{sandbox: true}, cwd, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "host.docker.internal:5432 (private)") || !strings.Contains(buf.String(), "pypi.org:443") {
		t.Errorf("startup line = %q, want host.docker.internal:5432 (private) and plain pypi.org:443", buf.String())
	}

	// Auth metadata is active, and startup names the header and source variable
	// (never the secret). An unset variable is called out so the line doesn't
	// read as active injection.
	buf.Reset()
	t.Setenv("EXAMPLE_TOKEN", "")
	if err := os.WriteFile(filepath.Join(cwd, ".rnes", "policy.yaml"), []byte("policy: v1\nmode: allowlist\nhosts: {\"api.example.com:443\": {key: Authorization, value: EXAMPLE_TOKEN, format: \"Bearer {value}\"}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePolicy(cliConfig{sandbox: true}, cwd, &buf); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"auth: api.example.com:443", "Authorization", "EXAMPLE_TOKEN", "Bearer {value}", "EXAMPLE_TOKEN (not set)"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("startup output = %q, want it to mention %q", buf.String(), want)
		}
	}

	// A captured RNES_* key counts even though parseFlags already unset it.
	buf.Reset()
	if err := os.WriteFile(filepath.Join(cwd, ".rnes", "policy.yaml"), []byte("policy: v1\nmode: allowlist\nhosts: {\"openrouter.ai:443\": {key: Authorization, value: RNES_OPENROUTER_API_KEY, format: \"Bearer {value}\"}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePolicy(cliConfig{sandbox: true, openrouterKey: "sk-or-SECRET"}, cwd, &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "RNES_OPENROUTER_API_KEY (not set)") {
		t.Errorf("startup output = %q, must not mark a captured key as not set", buf.String())
	}

	// Host mode notes a legacy policy.txt instead of silently ignoring it.
	legacyCwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(legacyCwd, ".rnes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyCwd, ".rnes", "policy.txt"), []byte("pypi.org:443\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if _, err := resolvePolicy(cliConfig{}, legacyCwd, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), ".rnes/policy.txt is no longer read") || !strings.Contains(buf.String(), ".rnes/policy.yaml") {
		t.Errorf("host mode legacy output = %q, want a conversion note", buf.String())
	}
}

func TestCheckTrailingArgsRejectsPositionalsOutsideThePassthrough(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
		args []string
		want string // empty means no error
	}{
		{"no arguments", []string{"rnes", "-sandbox"}, nil, ""},
		{"args behind the terminator", []string{"rnes", "-sandbox", "--", "--version"}, []string{"--version"}, ""},
		{"bare terminator", []string{"rnes", "--"}, nil, ""},
		{"positional before the terminator is an error", []string{"rnes", "proj", "-sandbox"}, []string{"proj", "-sandbox"}, `unexpected argument "proj"`},
		{"positional without a terminator is an error", []string{"rnes", "--version"}, []string{"--version"}, `unexpected argument "--version"`},
	} {
		err := checkTrailingArgs(tc.argv, tc.args)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: err = %v, want nil", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "--") {
			t.Errorf("%s: err = %v, want one containing %q and \"--\"", tc.name, err, tc.want)
		}
	}
}

func TestNewSessionDropsTheOpenRouterKeyForACloudHarness(t *testing.T) {
	// The drop must happen before anything downstream runs, so the session
	// never sees a credential that only a model-server harness would use.
	var buf bytes.Buffer
	cfg, _, _, err := newSession(cliConfig{sandbox: true, harness: "agy", openrouterKey: "sk-or-x"}, t.TempDir(), t.TempDir(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.openrouterKey != "" {
		t.Errorf("openrouterKey = %q, want it dropped", cfg.openrouterKey)
	}
	if !strings.Contains(buf.String(), "RNES_OPENROUTER_API_KEY is ignored") {
		t.Errorf("output = %q, want the ignore note", buf.String())
	}
}

func TestNewSessionDropsTheMistralKeyForACloudHarness(t *testing.T) {
	var buf bytes.Buffer
	cfg, _, _, err := newSession(cliConfig{sandbox: true, harness: "agy", mistralKey: "mis-x"}, t.TempDir(), t.TempDir(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.mistralKey != "" {
		t.Errorf("mistralKey = %q, want it dropped", cfg.mistralKey)
	}
	if !strings.Contains(buf.String(), "RNES_MISTRAL_API_KEY is ignored") {
		t.Errorf("output = %q, want the ignore note", buf.String())
	}
}

func TestNewSessionRejectsModelServerFlagsForACloudHarness(t *testing.T) {
	_, _, _, err := newSession(cliConfig{sandbox: true, harness: "agy", hostSet: true, portSet: true}, t.TempDir(), t.TempDir(), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "-host") {
		t.Fatalf("newSession(agy, -host -port) = %v, want a -host error", err)
	}
}

func TestNewSessionKeepsTheKeyAndFlagsForAModelServerHarness(t *testing.T) {
	var buf bytes.Buffer
	cfg, h, _, err := newSession(cliConfig{sandbox: true, harness: "opencode", openrouterKey: "sk-or-x", mistralKey: "mis-x"}, t.TempDir(), t.TempDir(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.openrouterKey != "sk-or-x" {
		t.Errorf("openrouterKey = %q, want it kept", cfg.openrouterKey)
	}
	if cfg.mistralKey != "mis-x" {
		t.Errorf("mistralKey = %q, want it kept", cfg.mistralKey)
	}
	if _, ok := h.(*harness.Sandbox); !ok {
		t.Errorf("harness = %T, want *harness.Sandbox", h)
	}
	if strings.Contains(buf.String(), "ignored") {
		t.Errorf("output = %q, want no ignore note", buf.String())
	}
}

func TestNewSessionRejectsAnUnknownHarness(t *testing.T) {
	_, _, _, err := newSession(cliConfig{sandbox: true, harness: "nope"}, t.TempDir(), t.TempDir(), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unknown harness") {
		t.Fatalf("newSession(nope) = %v, want an unknown-harness error", err)
	}
}

func TestCheckModelServerFlagsRejectsHostAndPortForCloudHarnesses(t *testing.T) {
	for _, tc := range []struct {
		name             string
		cfg              cliConfig
		needsModelServer bool
		want             string
	}{
		{"model server accepts -host and -port", cliConfig{harness: "opencode", hostSet: true, portSet: true}, true, ""},
		{"cloud harness accepts neither flag being set", cliConfig{harness: "agy"}, false, ""},
		{"cloud harness rejects -host", cliConfig{harness: "agy", hostSet: true}, false, "-host cannot be used with -harness agy"},
		{"cloud harness rejects -port", cliConfig{harness: "agy", portSet: true}, false, "-port cannot be used with -harness agy"},
		{"cloud harness rejects both", cliConfig{harness: "agy", hostSet: true, portSet: true}, false, "-host and -port cannot be used with -harness agy"},
	} {
		err := checkModelServerFlags(tc.cfg, tc.needsModelServer)
		if tc.want == "" {
			if err != nil {
				t.Errorf("%s: err = %v, want nil", tc.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want one containing %q", tc.name, err, tc.want)
		}
	}
}

func TestHarnessOptionsCarryModelSetAndTrailingArgs(t *testing.T) {
	cfg := cliConfig{
		sandbox:  true,
		modelSet: true,
		args:     []string{"--continue", "--mode", "plan"},
	}
	opts := harnessOptions(cfg, nil, nil)
	if !opts.ModelSet || strings.Join(opts.Args, " ") != "--continue --mode plan" {
		t.Errorf("options = ModelSet=%v Args=%v, want true and the trailing args", opts.ModelSet, opts.Args)
	}
	if !opts.Sandbox {
		t.Error("Sandbox was not carried over")
	}
	if plain := harnessOptions(cliConfig{}, nil, nil); plain.ModelSet || len(plain.Args) != 0 {
		t.Errorf("default options = ModelSet=%v Args=%v, want false and none", plain.ModelSet, plain.Args)
	}
}

func TestRebuildAllHarnessesOnlyWithoutExplicitHarness(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  cliConfig
		want bool
	}{
		{"not updating", cliConfig{}, false},
		{"update without -harness rebuilds all", cliConfig{sandboxUpdate: true}, true},
		{"update with -harness is scoped", cliConfig{sandboxUpdate: true, harnessSet: true}, false},
	} {
		if got := rebuildAllHarnesses(tc.cfg); got != tc.want {
			t.Errorf("%s: rebuildAllHarnesses = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestResolveSkillsPrefersTheActiveHarnessGlobalFolder(t *testing.T) {
	home, cwd := t.TempDir(), t.TempDir()
	agyDir := filepath.Join(home, ".gemini", "config", "skills", "shared")
	ocDir := filepath.Join(home, ".config", "opencode", "skills", "shared")
	for _, d := range []string{agyDir, ocDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte("---\nname: shared\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		harness string
		want    string
	}{
		{"agy", filepath.Join(".gemini", "config", "skills", "shared")},
		{"opencode", filepath.Join(".config", "opencode", "skills", "shared")},
	} {
		var buf bytes.Buffer
		got, err := resolveSkills(cliConfig{sandbox: true, harness: tc.harness, skills: stringList{"all"}}, home, cwd, &buf)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: got %v, %v", tc.harness, got, err)
		}
		if !strings.Contains(got[0].Dir, tc.want) {
			t.Errorf("%s: attached %q, want the %s copy", tc.harness, got[0].Dir, tc.want)
		}
		if !strings.Contains(buf.String(), "shadowing") {
			t.Errorf("%s: output = %q, want a shadowing warning", tc.harness, buf.String())
		}
	}
}

func TestWebAndNoWebAreMutuallyExclusive(t *testing.T) {
	if err := (cliConfig{web: true, noWeb: true, harness: "opencode"}).validate(); err == nil || !strings.Contains(err.Error(), "-web") {
		t.Errorf("validate(-web -no-web) = %v, want an error", err)
	}
	if err := (cliConfig{web: true, harness: "opencode"}).validate(); err != nil {
		t.Errorf("validate(-web) = %v", err)
	}
	if err := (cliConfig{noWeb: true, harness: "opencode"}).validate(); err != nil {
		t.Errorf("validate(-no-web) = %v", err)
	}
	if err := (cliConfig{web: true, harness: "agy"}).validate(); err == nil || !strings.Contains(err.Error(), "-harness opencode") {
		t.Errorf("validate(-web with agy) = %v, want an error", err)
	}
}

func TestValidateRejectsNoLlamaWithHostAndPortOnHost(t *testing.T) {
	for _, cfg := range []cliConfig{
		{noLlama: true, hostSet: true},
		{noLlama: true, portSet: true},
		{noLlama: true, hostSet: true, portSet: true},
	} {
		if err := cfg.validate(); err == nil || !strings.Contains(err.Error(), "-no-llama") {
			t.Errorf("validate(%+v) = %v, want an error naming -no-llama", cfg, err)
		}
	}
	// With -sandbox the check happens later in newSession (which knows the
	// harness), so validate alone accepts it.
	if err := (cliConfig{noLlama: true, sandbox: true, hostSet: true}).validate(); err != nil {
		t.Errorf("validate(noLlama+sandbox+host) = %v, want nil (checked in newSession)", err)
	}
	// Without -no-llama, -host on the host is fine.
	if err := (cliConfig{hostSet: true}).validate(); err != nil {
		t.Errorf("validate(host) = %v, want nil", err)
	}
}

func TestIgnoresCloudKeysOnlyForAgy(t *testing.T) {
	for _, tc := range []struct {
		harness string
		noLlama bool
		want    bool
	}{
		{"agy", false, true},
		{"agy", true, true},
		{"opencode", false, false},
		{"opencode", true, false},
		{"vibe", false, false},
		{"vibe", true, false},
	} {
		c := cliConfig{sandbox: true, harness: tc.harness, noLlama: tc.noLlama}
		if got := c.ignoresCloudKeys(); got != tc.want {
			t.Errorf("ignoresCloudKeys(harness=%s, noLlama=%v) = %v, want %v", tc.harness, tc.noLlama, got, tc.want)
		}
	}
	// Without -sandbox, keys are dropped earlier (sessionCredential), so
	// ignoresCloudKeys is always false.
	if (cliConfig{harness: "agy"}).ignoresCloudKeys() {
		t.Error("ignoresCloudKeys without -sandbox = true, want false")
	}
}

func TestUsesMistral(t *testing.T) {
	for _, tc := range []struct {
		harness string
		want    bool
	}{
		{"opencode", true},
		{"vibe", true},
		{"agy", false},
	} {
		if got := (cliConfig{harness: tc.harness}).usesMistral(); got != tc.want {
			t.Errorf("usesMistral(%s) = %v, want %v", tc.harness, got, tc.want)
		}
	}
}

func TestNewSessionKeepsCloudKeysWithNoLlamaFlag(t *testing.T) {
	// With -cloud, opencode and vibe keep their cloud keys: those keys are
	// the point of the session.
	for _, harnessName := range []string{"opencode", "vibe"} {
		var buf bytes.Buffer
		cfg, _, _, err := newSession(cliConfig{sandbox: true, noLlama: true, harness: harnessName, mistralKey: "mis-x"}, t.TempDir(), t.TempDir(), &buf)
		if err != nil {
			t.Fatalf("newSession(%s, -no-llama): %v", harnessName, err)
		}
		if cfg.mistralKey != "mis-x" {
			t.Errorf("%s: mistralKey = %q, want it kept with -no-llama", harnessName, cfg.mistralKey)
		}
		if strings.Contains(buf.String(), "ignored") {
			t.Errorf("%s: output = %q, want no ignore note", harnessName, buf.String())
		}
	}
	// opencode also keeps the OpenRouter key with -no-llama.
	var buf bytes.Buffer
	cfg, _, _, err := newSession(cliConfig{sandbox: true, noLlama: true, harness: "opencode", openrouterKey: "sk-or-x"}, t.TempDir(), t.TempDir(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.openrouterKey != "sk-or-x" {
		t.Errorf("opencode: openrouterKey = %q, want it kept with -no-llama", cfg.openrouterKey)
	}
}

func TestNewSessionStillDropsCloudKeysForAgyWithNoLlamaFlag(t *testing.T) {
	// agy has no OpenRouter or Mistral provider, so -no-llama must not keep
	// those keys: they would sit in the sandbox unused.
	var buf bytes.Buffer
	cfg, _, _, err := newSession(cliConfig{sandbox: true, noLlama: true, harness: "agy", mistralKey: "mis-x", openrouterKey: "sk-or-x"}, t.TempDir(), t.TempDir(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.mistralKey != "" {
		t.Errorf("mistralKey = %q, want it dropped for agy even with -no-llama", cfg.mistralKey)
	}
	if cfg.openrouterKey != "" {
		t.Errorf("openrouterKey = %q, want it dropped for agy even with -no-llama", cfg.openrouterKey)
	}
	if !strings.Contains(buf.String(), "RNES_MISTRAL_API_KEY is ignored") || !strings.Contains(buf.String(), "RNES_OPENROUTER_API_KEY is ignored") {
		t.Errorf("output = %q, want both ignore notes", buf.String())
	}
}

func TestCheckModelServerFlagsMentionsNoLlama(t *testing.T) {
	err := checkModelServerFlags(cliConfig{noLlama: true, harness: "opencode", hostSet: true}, false)
	if err == nil || !strings.Contains(err.Error(), "-no-llama") {
		t.Errorf("err = %v, want one naming -no-llama", err)
	}
	// Without -no-llama, the error names the harness as before.
	err = checkModelServerFlags(cliConfig{harness: "agy", portSet: true}, false)
	if err == nil || !strings.Contains(err.Error(), "-harness agy") {
		t.Errorf("err = %v, want one naming -harness agy", err)
	}
}

func TestHarnessOptionsCarryNoLlama(t *testing.T) {
	opts := harnessOptions(cliConfig{noLlama: true}, nil, nil)
	if !opts.NoLlama {
		t.Error("NoLlama was not carried over")
	}
	if plain := harnessOptions(cliConfig{}, nil, nil); plain.NoLlama {
		t.Error("default options have NoLlama=true, want false")
	}
}
