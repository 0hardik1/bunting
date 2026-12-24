package main

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// The texts that the user can copy. Bunting never runs them.

// safeWord has the characters that no shell changes. "=" and "~" are special
// at the start of a word in zsh.
var safeWord = regexp.MustCompile(`^[A-Za-z0-9_@%+:,./-][A-Za-z0-9_@%+=:,./-]*$`)

// shellQuote makes one argument for sh, bash and zsh. The name of a context
// can have any character.
func shellQuote(s string) string {
	if safeWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// kubectl returns a command for the context of the page. The namespace is
// empty for objects of the whole cluster.
func (c *checker) kubectl(ns string, args ...string) string {
	words := []string{"kubectl", "--context", c.opts.Context}
	if ns != "" {
		words = append(words, "-n", ns)
	}
	words = append(words, args...)
	for i := range words {
		words[i] = shellQuote(words[i])
	}
	return strings.Join(words, " ")
}

var (
	plainYAML = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_./-]*$`)
	// YAML reads these words as a boolean or as nothing.
	yamlWord = regexp.MustCompile(`^(?i:y|n|yes|no|on|off|true|false|null)$`)
)

// yamlText writes a string for a YAML text, with quotes if they are
// necessary.
func yamlText(s string) string {
	if plainYAML.MatchString(s) && !yamlWord.MatchString(s) {
		return s
	}
	return strconv.Quote(s)
}

// safeToCopy tells if a fix does what it looks like. The names of some kinds,
// such as ClusterRoleBinding, can have control characters. A terminal can
// read one as the Enter key, also between quotes.
func safeToCopy(f Fix) bool {
	return f.Text != "" && !strings.ContainsFunc(f.Text, func(r rune) bool {
		return unicode.IsControl(r) && (r != '\n' || f.Lang != "yaml") || unicode.Is(unicode.Cf, r)
	})
}

func readFix(label, command string) Fix { return Fix{Label: label, Lang: "sh", Text: command} }

func changeFix(label, command, note string) Fix {
	return Fix{Label: label, Lang: "sh", Text: command, Changes: true, Note: note}
}

func yamlFix(label, text, note string) Fix {
	return Fix{Label: label, Lang: "yaml", Text: text, Changes: true, Note: note}
}

// target is the name of an object for kubectl: "deployment/api".
func target(r ObjectRef) string {
	if strings.Contains(r.Key, ".") && !isBuiltinGroup(strings.SplitN(r.Key, ".", 2)[1]) {
		return r.Key + "/" + r.Name
	}
	return strings.ToLower(r.Kind) + "/" + r.Name
}

func (c *checker) describeFix(r ObjectRef) Fix {
	return readFix("Show the details of the "+kindText(r.Kind), c.kubectl(r.Namespace, "describe", target(r)))
}

// kindText writes a kind in a sentence: "pod", but "StatefulSet".
func kindText(kind string) string {
	switch kind {
	case "Pod", "Node", "Namespace":
		return strings.ToLower(kind)
	}
	return kind
}

// previousLogFix shows the end of the log of the container that stopped.
func (c *checker) previousLogFix(ns, pod, container string) Fix {
	return readFix("Show the log before the last stop",
		c.kubectl(ns, "logs", pod, "-c", container, "--previous", "--tail=100"))
}

// rollbackFix goes back to the revision before the current one. It exists
// only when the last change is recent: an old revision is not a repair.
func (c *checker) rollbackFix(w *workload) []Fix {
	rs := c.revisions[objKey(w.ref)]
	if w.ref.Kind != "Deployment" || len(rs) < 2 || c.since(rs[0].created) > rolloutEvidenceAge {
		return nil
	}
	return []Fix{changeFix(fmt.Sprintf("Go back to revision %d", rs[1].revision),
		c.kubectl(w.ref.Namespace, "rollout", "undo", target(w.ref), fmt.Sprintf("--to-revision=%d", rs[1].revision)),
		w.note("This replaces all pods with the version before the last change."))}
}

// canSetResources tells if "kubectl set resources" works for a workload.
func canSetResources(kind string) bool {
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "CronJob":
		return true
	}
	return false
}

func (c *checker) setResourcesFix(label string, w *workload, container, requests, limits, note string) Fix {
	args := []string{"set", "resources", target(w.ref), "-c", container}
	if requests != "" {
		args = append(args, "--requests="+requests)
	}
	if limits != "" {
		args = append(args, "--limits="+limits)
	}
	return changeFix(label, c.kubectl(w.ref.Namespace, args...), w.note(note))
}

// note adds a warning when another tool writes the workload.
func (w *workload) note(text string) string {
	if w.managed == "" {
		return text
	}
	return text + " " + w.managed + " manages this workload: make the change there also, or it can disappear."
}

const (
	kib = 1 << 10
	mib = 1 << 20
	gib = 1 << 30
	tib = 1 << 40
)

// memText writes an amount of memory for people: "1.5Gi".
func memText(b float64) string {
	for _, u := range []struct {
		size float64
		name string
	}{{tib, "Ti"}, {gib, "Gi"}, {mib, "Mi"}, {kib, "Ki"}} {
		if b >= u.size {
			return shortNumber(b/u.size) + u.name
		}
	}
	return shortNumber(b)
}

// cpuText writes an amount of CPU for people: "250m" or "1.5".
func cpuText(cores float64) string {
	if cores < 1 {
		return fmt.Sprintf("%.0fm", cores*1000)
	}
	return shortNumber(cores)
}

func shortNumber(v float64) string {
	if v >= 10 {
		return fmt.Sprintf("%.0f", v)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0")
}

// memQuantity and cpuQuantity write a value for a command. They round up.
func memQuantity(b float64) string {
	m := math.Ceil(b / mib)
	if m >= 1024 && math.Mod(m, 1024) == 0 {
		return fmt.Sprintf("%.0fGi", m/1024)
	}
	return fmt.Sprintf("%.0fMi", m)
}

func cpuQuantity(cores float64) string {
	return fmt.Sprintf("%.0fm", math.Ceil(cores*1000-1e-6))
}

// roundUp gives a value that a person would choose.
func roundUp(v, step float64) float64 { return math.Ceil(v/step-1e-9) * step }
