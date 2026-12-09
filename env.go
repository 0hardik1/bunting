package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"time"
)

// importLoginShellEnv reads the environment of the user's login shell and
// merges it into this process.
//
// A macOS app that starts from Finder or the Dock does not get the PATH,
// KUBECONFIG or cloud credentials variables from the shell profile. Without
// them, exec auth plugins such as aws, gke-gcloud-auth-plugin or kubelogin
// are not found. When the app starts from a terminal, the variables are
// already present and this changes nothing important.
func importLoginShellEnv() {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	const start, end = "__BUNTING_ENV_START__", "__BUNTING_ENV_END__"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, shell, "-ilc", "printf '"+start+"'; env -0; printf '"+end+"'")
	cmd.Stdin = nil
	cmd.Env = append(os.Environ(), "BUNTING_ENV_PROBE=1")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return
	}
	i := bytes.Index(out, []byte(start))
	j := bytes.LastIndex(out, []byte(end))
	if i < 0 || j < 0 || j <= i {
		return
	}
	body := out[i+len(start) : j]
	for _, kv := range bytes.Split(body, []byte{0}) {
		s := string(kv)
		eq := strings.IndexByte(s, '=')
		if eq <= 0 {
			continue
		}
		k, v := s[:eq], s[eq+1:]
		switch k {
		case "PATH":
			os.Setenv("PATH", mergePath(v, os.Getenv("PATH")))
		case "PWD", "OLDPWD", "SHLVL", "_", "TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "BUNTING_ENV_PROBE":
			// Values that only describe the shell session itself.
		default:
			if _, ok := os.LookupEnv(k); !ok {
				os.Setenv(k, v)
			}
		}
	}
}

func mergePath(first, second string) string {
	seen := map[string]bool{}
	var parts []string
	for _, p := range append(strings.Split(first, ":"), strings.Split(second, ":")...) {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		parts = append(parts, p)
	}
	return strings.Join(parts, ":")
}
