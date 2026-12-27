package harness

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/df3l0p/rnes/internal/opencodeconfig"
)

// Opencode drives opencode (github.com/anomalyco/opencode) as a Harness. Its
// config path is fixed to opencode's own default global config location, so
// rnes always merges into and points opencode at the same file it would use
// on its own.
type Opencode struct {
	configPath string
	args       []string
	// openWeb starts a known server, opens the web UI, and runs the TUI as a
	// client of it, so both share one session.
	openWeb bool
	// noLlama skips the local llama-server: the session uses the cloud
	// providers in the user's own config.
	noLlama bool
}

func newOpencode(opts Options) (Harness, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolving home directory: %w", err)
	}
	configPath := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	if opts.Sandbox {
		return newSandbox(opts, configPath), nil
	}
	return Opencode{configPath: configPath, args: opts.Args, openWeb: opts.WebOpen, noLlama: opts.NoLlama}, nil
}

// NeedsModelServer reports whether this host session uses a local
// llama-server. With -no-llama it does not: opencode runs against the cloud
// providers in the user's own config.
func (o Opencode) NeedsModelServer() bool {
	return !o.noLlama
}

func opencodeProfile(hostConfig string) sandboxProfile {
	return sandboxProfile{
		harness:             "opencode",
		needsModelServer:    true,
		usesGeneratedConfig: true,
		hostConfig:          hostConfig,
		renderConfig:        renderOpencodeConfig,
		setModel:            setOpencodeModel,
		openRouterEnv:       "OPENROUTER_API_KEY",
		mistralEnv:          "MISTRAL_API_KEY",
		skillsConfigHome:    containerConfigHome,
		skillsRelDir:        "opencode/skills",
		webUI:               true,
		containerArgs: func(_ string, _ bool, extraArgs []string) []string {
			// The model comes from the generated config's "model" default.
			return append([]string{"."}, extraArgs...)
		},
	}
}

// renderOpencodeConfig writes a copy of the host opencode config, with the
// provider pointed at baseURL as seen from inside a container, and every
// provider's literal apiKey stripped. With -no-llama (baseURL empty) no
// llama-server provider is added: the host config's own cloud providers are
// kept as-is (their keys stripped, replaced by proxy-injected placeholders).
func renderOpencodeConfig(s *Sandbox, hostConfig, providerKey, baseURL string, modelIDs []string) ([]byte, error) {
	var out []byte
	var err error
	if baseURL == "" {
		out, err = opencodeconfig.Read(hostConfig)
	} else {
		out, err = opencodeconfig.Render(hostConfig, providerKey, opencodeProvider(baseURL, modelIDs))
	}
	if err != nil {
		return nil, err
	}
	// A literal apiKey in any provider block must never reach the container:
	// for the proxied providers (openrouter, mistral) it would override the
	// placeholder and skip the proxy; for any other provider it would still
	// leak the credential into the sandbox, usable whenever a project policy
	// allow-lists its host. Strip them all, whatever the session's keys are.
	// This covers only the copy of the global host config: project-level
	// opencode configs inside the mounted workspace are the project's own
	// files, readable by the agent like any other workspace file, and are
	// loaded as-is.
	out, dropped, err := opencodeconfig.DropProviderAPIKeys(out)
	if err != nil {
		return nil, err
	}
	if len(dropped) > 0 {
		// Only the proxied providers get their key back (the proxy injects
		// it); every other dropped provider just loses access, so the
		// warning must say which is which instead of claiming the proxy
		// covers them all.
		var proxied, lost []string
		injected := map[string]string{}
		for _, id := range dropped {
			if env, ok := s.injectedFrom(cloudProviderHosts[id]); ok {
				proxied = append(proxied, id)
				injected[id] = env
				continue
			}
			lost = append(lost, id)
		}
		fmt.Fprintf(os.Stderr, "rnes: warning: removed the apiKey of %s from the sandbox's copy of your opencode config so it never reaches the container", strings.Join(dropped, ", "))
		if len(proxied) > 0 {
			var from []string
			for _, id := range proxied {
				from = append(from, id+" (from "+injected[id]+")")
			}
			fmt.Fprintf(os.Stderr, "; the proxy injects its key for %s", strings.Join(from, ", "))
		}
		if len(lost) > 0 {
			fmt.Fprintf(os.Stderr, "; %s models don't work in the sandbox without a key of their own", strings.Join(lost, ", "))
		}
		fmt.Fprintln(os.Stderr)
	}
	return out, nil
}

// setOpencodeModel sets the generated config's default model, which opencode
// names as "provider/model".
func setOpencodeModel(raw []byte, providerKey, modelID string) ([]byte, error) {
	return opencodeconfig.SetModel(raw, providerKey+"/"+modelID)
}

// opencodeProvider builds the provider block that points opencode at a
// llama-server at baseURL, offering modelIDs. The package is an AI SDK
// package, so it carries opencode v2's "aisdk:" prefix.
func opencodeProvider(baseURL string, modelIDs []string) opencodeconfig.Provider {
	models := make(map[string]interface{}, len(modelIDs))
	for _, id := range modelIDs {
		models[id] = map[string]interface{}{"name": id + " (local)"}
	}
	return opencodeconfig.Provider{
		Package:  "aisdk:@ai-sdk/openai-compatible",
		Name:     "llama-server (local)",
		Settings: map[string]interface{}{"baseURL": baseURL + "/v1"},
		Models:   models,
	}
}

func (o Opencode) Available() error {
	if _, err := exec.LookPath("opencode"); err != nil {
		return fmt.Errorf("opencode not found on PATH: %w", err)
	}
	out, err := exec.Command("opencode", "--version").Output()
	if err != nil {
		return fmt.Errorf("running opencode --version: %w", err)
	}
	return opencodeIsV2(string(out))
}

// versionRE finds the first "major.minor" version in --version output,
// with an optional "v", so "opencode v2.0.32", "2.0.32" and a version
// followed by a build date or hash all parse the same.
var versionRE = regexp.MustCompile(`(?:^|\s)v?(\d+)\.\d+`)

// opencodeIsV2 reports an error unless out (the output of opencode
// --version) says major version 2.
func opencodeIsV2(out string) error {
	if m := versionRE.FindStringSubmatch(out); m != nil && m[1] == "2" {
		return nil
	}
	return fmt.Errorf("rnes requires opencode v2, got %q", strings.TrimSpace(out))
}

func (o Opencode) Configure(providerKey, baseURL string, modelIDs []string) error {
	return opencodeconfig.Merge(o.configPath, providerKey, opencodeProvider(baseURL, modelIDs))
}

func (o Opencode) Run(dir, providerKey, modelID string) error {
	// The full TUI takes no model flag, and rewriting the user's configured
	// default model would outlive the session. So on the host the session
	// starts on whatever model opencode would pick anyway, and the
	// llama-server models are one /models selection away. providerKey and
	// modelID are only used by the sandbox, which writes them into its
	// session-local config.
	env := append(os.Environ(), "OPENCODE_CONFIG="+o.configPath)
	if o.openWeb {
		return o.runWithWeb(dir, env)
	}
	cmd := exec.Command("opencode", append([]string{"."}, o.args...)...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// runWithWeb starts opencode's server with a known port and password, opens a
// pairing link in the browser, then runs the TUI connected to that same
// server. Both are clients of one server, so they see the same live session.
func (o Opencode) runWithWeb(dir string, env []string) error {
	password, err := newWebPassword()
	if err != nil {
		return err
	}
	port, err := freePort()
	if err != nil {
		return err
	}
	env = withEnv(env, webPasswordEnv, password)
	base := webBaseURL(port)

	// The server's log must not share the terminal with the TUI.
	logPath := filepath.Join(os.TempDir(), fmt.Sprintf("rnes-opencode-serve-%d.log", os.Getpid()))
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("creating the web server log: %w", err)
	}
	defer logFile.Close()

	server := exec.Command("opencode", serveArgs(port)...)
	server.Dir = dir
	server.Env = env
	server.Stdout, server.Stderr = logFile, logFile
	if err := server.Start(); err != nil {
		return fmt.Errorf("starting the web server: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		server.Wait()
		close(exited)
	}()
	defer func() {
		if server.Process != nil {
			server.Process.Kill()
		}
		<-exited
	}()

	if err := waitWebReady(base, password, webReadyTimeout, exited); err != nil {
		return fmt.Errorf("%w (see log: %s)", err, logPath)
	}
	link, err := pairLink(base, password)
	if err != nil {
		return fmt.Errorf("%w (see log: %s)", err, logPath)
	}
	fmt.Fprintf(os.Stderr, "rnes: web server: %s (log: %s)\n", base, logPath)
	printWebLink(link)

	cmd := exec.Command("opencode", append(tuiServerArgs(base), o.args...)...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
