package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"sigs.k8s.io/yaml"
)

// Everything that goes to the AI passes this file. There are two layers:
//
//   - redactObject knows Kubernetes objects. It hides whole fields: the data
//     of Secrets and ConfigMaps, and the literal values of env variables.
//   - redactText knows no structure. It finds credentials in free text: logs,
//     events, commands, annotations.
//
// The text rules prefer to hide too much, but they must keep normal messages
// such as "secret not found" complete, because the AI needs these.

// redactedText replaces a value.
const redactedText = "[hidden]"

var (
	redactRePEM = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]+-----.*?-----END [A-Z0-9 ]+-----`)
	// A block without an end: the text was cut.
	redactRePEMOpen = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]+-----[A-Za-z0-9+/=\s\\]*`)
	redactReJWT     = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}(?:\.[A-Za-z0-9_-]+)*`)
	redactReAWSKey  = regexp.MustCompile(`\b(?:AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b(?:[:,/\s]+[A-Za-z0-9/+]{40}\b)?`)
	// Tokens with a known start.
	redactReTokens = regexp.MustCompile(`\b(?:` + strings.Join([]string{
		`gh[pousr]_[A-Za-z0-9]{16,}`,
		`github_pat_[A-Za-z0-9_]{16,}`,
		`xox[a-z]-[A-Za-z0-9-]{8,}`,
		`xapp-[A-Za-z0-9-]{8,}`,
		`gl(?:pat|dt|rt|ptt|ft|soat|cbt|imt|agent|oas)-[A-Za-z0-9_.-]{16,}`,
		`AIza[A-Za-z0-9_-]{30,}`,
		`ya29\.[A-Za-z0-9_-]{16,}`,
		`(?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{10,}`,
		`whsec_[A-Za-z0-9+/]{16,}`,
		`npm_[A-Za-z0-9]{30,}`,
		`hf_[A-Za-z0-9]{30,}`,
		`dckr_(?:pat|oat)_[A-Za-z0-9_-]{16,}`,
		`do[opr]_v1_[a-f0-9]{32,}`,
		`hv[sbr]\.[A-Za-z0-9_-]{16,}`,
		`SG\.[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`,
		`AGE-SECRET-KEY-1[A-Z0-9]{20,}`,
	}, "|") + `)`)
	// "sk-" can also start the name of a pod. Names have no capital letters,
	// see redactText.
	redactReSK       = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`)
	redactReWebhooks = regexp.MustCompile(`((?:hooks\.slack\.com/(?:services|workflows|triggers)|discord(?:app)?\.com/api/webhooks|outlook\.office(?:365)?\.com/webhook|webhook\.office\.com/webhookb2)/)[^\s"'<>\\]+`)
	redactReTelegram = regexp.MustCompile(`(api\.telegram\.org/(?:file/)?bot)[^/\s"'<>\\]+`)
	redactReOracle   = regexp.MustCompile(`(?i)(jdbc:oracle:[a-z]+:[^/\s:@"']+/)[^\s"']+@`)
	// "password hunter2" and "AWS_SECRET_ACCESS_KEY abc...": a value after a
	// space.
	redactReSpaced = regexp.MustCompile(`\b((?i:password|passwd|passphrase)|[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+)([ \t]+)([^\s"',;:=()\[\]]{6,})`)
	redactReSigned = regexp.MustCompile(`(?i)([?&](?:sig|signature|x-amz-signature|x-amz-credential|x-amz-security-token|x-goog-signature|x-goog-credential)=)[^&\s"'<>\\]+`)

	redactReScheme = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://`)
	// user:password@host:port without a scheme, and the DSN of a Go driver:
	// user:password@tcp(host:port).
	redactReUserHost = regexp.MustCompile(`([A-Za-z0-9_.-]+):([^\s@:/"']+)@([A-Za-z0-9.-]+:\d{2,5}\b|(?:tcp|unix|udp)\()`)

	redactReAuthScheme = regexp.MustCompile(`(?i)\b(bearer|basic)([ \t]+)([A-Za-z0-9+/_.~-]{6,}=*)`)
	redactReAuthHeader = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization\\*["']?[ \t]*[:=][ \t]*\\*["']?)(bearer|basic|token|negotiate|apikey|digest|aws4-hmac-sha256)([ \t]+)([^\r\n"'\\]+)`)
	redactReCookie     = regexp.MustCompile(`(?i)\b((?:set-)?cookie\\*["']?[ \t]*:[ \t]*\\*["']?)([^\r\n"'\\]*=[^\r\n"'\\]*)`)

	reLongBase64 = regexp.MustCompile(`[A-Za-z0-9+/_-]{60,}={0,2}`)

	// A key and its separator. The value is read by redactRange.
	redactReKeySep = regexp.MustCompile(`([A-Za-z0-9_][A-Za-z0-9_.-]*)((?:\\*["'])?[ \t]*(?:=>|:=|==?|:)[ \t]*)`)
	redactReFlag   = regexp.MustCompile(`(?:^|[\s"'\[,])--?([A-Za-z][A-Za-z0-9_-]+)[ \t]+`)
	// An env variable of a manifest: the name on one line, the value on the
	// next one, or both in one JSON object.
	redactReNameValue = regexp.MustCompile(`\\*["']?\b(?:name|key)\\*["']?\s*:\s*\\*["']?([A-Za-z0-9_./-]+)\\*["']?\s*,?\s*\\*["']?value\\*["']?\s*:[ \t]*`)
	// mysql -psecret, curl -u user:secret, redis-cli -a secret.
	redactReMySQL    = regexp.MustCompile(`(\b(?:mysql|mysqldump|mysqladmin|mariadb|mariadb-dump|mariadb-admin)\b[^|;&\n]*?\s-p)([^\s"']+)`)
	redactReCurlUser = regexp.MustCompile(`(\s(?:-u|--user|--proxy-user)[ =]?["']?[^\s:"'=]+:)([^\s"']+)`)
	redactReRedisCLI = regexp.MustCompile(`((?:\b(?:redis-cli|valkey-cli)\b[^|;&\n]*?\s-a|\bsshpass\s+-p) ?)([^\s"']+)`)

	redactReReference = regexp.MustCompile(`^(?:\$\{[A-Za-z0-9_.]+\}|\$\([A-Za-z0-9_.]+\)|\$[A-Z_][A-Z0-9_]+|\*+|•+|x{4,}|\(hidden.*|<(?:none|nil|unset|unknown|redacted|hidden|masked|set to the key [^>]*)>|\[hidden\].*|\[?REDACTED\]?)$`)
	redactReNumber    = regexp.MustCompile(`^[0-9][0-9.,_]*[a-zA-Z%]{0,2}$`)
	redactRePath      = regexp.MustCompile(`^/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)+/?$`)
	redactReObjectRef = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9.-]*$`)
	redactReNextPair  = regexp.MustCompile(`^[;&,]\s*(?:$|["']?[A-Za-z_][A-Za-z0-9_ .-]*["']?\s*[=:])`)
)

// redactMargin is the part of a text that is thrown away after a cut.
const redactMargin = 1024

// redactAndCut hides the credentials and then makes the text short. In the
// other order, a credential that is cut in its middle has no form that the
// rules know: "postgres://app:secr". cut: the caller cut s already.
func redactAndCut(s string, n int, cut bool) string {
	if most := 4*n + redactMargin; len(s) > most {
		s, cut = strings.ToValidUTF8(s[:most], ""), true
	}
	s = redactText(s)
	if cut {
		// The end can have the start of a credential.
		return strings.TrimSuffix(aiCut(s, min(n, max(len(s)-redactMargin, 0))), "…") + "…"
	}
	return aiCut(s, n)
}

// redactText hides the credentials in free text. It keeps the name of a
// value and replaces the value with [hidden].
func redactText(s string) string {
	if len(s) < 6 {
		return s
	}
	if strings.Contains(s, "-----BEGIN ") {
		s = redactRePEM.ReplaceAllString(s, redactedText)
		s = redactRePEMOpen.ReplaceAllString(s, redactedText)
	}
	s = redactReJWT.ReplaceAllString(s, redactedText)
	s = redactReAWSKey.ReplaceAllString(s, redactedText)
	s = redactReTokens.ReplaceAllString(s, redactedText)
	s = redactReSK.ReplaceAllStringFunc(s, func(m string) string {
		if redactHasUpper(m) && redactHasDigit(m) {
			return redactedText
		}
		return m
	})
	s = redactReTelegram.ReplaceAllString(s, "${1}"+redactedText)
	s = redactReOracle.ReplaceAllString(s, "${1}"+redactedText+"@")
	s = redactURLs(s)
	s = redactReAuthHeader.ReplaceAllStringFunc(s, func(m string) string {
		p := redactReAuthHeader.FindStringSubmatch(m)
		rest := ""
		switch strings.ToLower(p[2]) {
		case "digest", "aws4-hmac-sha256":
			// The credentials are a list of pairs, up to the end.
		default:
			if i := strings.IndexAny(p[4], " \t,;"); i >= 0 {
				rest = p[4][i:]
				if !redactIsToken(p[4][:i]) {
					return m // "Authorization: token expired for ..."
				}
			}
		}
		return p[1] + p[2] + p[3] + redactedText + rest
	})
	s = redactReAuthScheme.ReplaceAllStringFunc(s, func(m string) string {
		p := redactReAuthScheme.FindStringSubmatch(m)
		if !redactIsToken(p[3]) {
			return m
		}
		return p[1] + p[2] + redactedText
	})
	s = redactReCookie.ReplaceAllString(s, "${1}"+redactedText)
	s = redactReMySQL.ReplaceAllString(s, "${1}"+redactedText)
	s = redactReRedisCLI.ReplaceAllString(s, "${1}"+redactedText)
	s = redactReCurlUser.ReplaceAllStringFunc(s, func(m string) string {
		p := redactReCurlUser.FindStringSubmatch(m)
		if redactReNumber.MatchString(p[2]) {
			return m // the user and the group of a process
		}
		return p[1] + redactedText
	})
	s = redactPairs(s)
	s = redactReSpaced.ReplaceAllStringFunc(s, func(m string) string {
		p := redactReSpaced.FindStringSubmatch(m)
		if class := credentialKey(p[1]); class != credPassword && class != credToken || !redactHasDigit(p[3]) {
			return m
		}
		return p[1] + p[2] + redactedText
	})
	s = reLongBase64.ReplaceAllStringFunc(s, func(m string) string {
		if redactIsMixed(m) {
			return redactedText
		}
		return m
	})
	return s
}

// redactURLs hides the password in URLs, and tokens in the query.
func redactURLs(s string) string {
	s = redactReWebhooks.ReplaceAllString(s, "${1}"+redactedText)
	s = redactReSigned.ReplaceAllString(s, "${1}"+redactedText)
	if locs := redactReScheme.FindAllStringIndex(s, -1); locs != nil {
		var b strings.Builder
		last := 0
		for i, loc := range locs {
			end := len(s)
			if i+1 < len(locs) {
				end = locs[i+1][0]
			}
			rest := s[loc[1]:end]
			if j := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'<>`", r) }); j >= 0 {
				rest = rest[:j]
			}
			from, to, ok := redactURLPassword(rest)
			if !ok {
				continue
			}
			b.WriteString(s[last : loc[1]+from])
			b.WriteString(redactedText)
			last = loc[1] + to
		}
		b.WriteString(s[last:])
		s = b.String()
	}
	return redactReUserHost.ReplaceAllStringFunc(s, func(m string) string {
		p := redactReUserHost.FindStringSubmatch(m)
		if strings.HasPrefix(p[3], "sha256:") || strings.HasPrefix(p[3], "sha512:") || p[2] == redactedText {
			return m // the digest of an image
		}
		return p[1] + ":" + redactedText + "@" + p[3]
	})
}

// redactURLPassword finds the password in the part of a URL after "://".
func redactURLPassword(rest string) (from, to int, ok bool) {
	host := len(rest)
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host = i
	}
	at := strings.LastIndexByte(rest[:host], '@')
	colon := strings.IndexByte(rest[:host], ':')
	if at < 0 {
		// A password can have a slash that is not encoded. Without a port
		// after the colon, the text up to the last "@" is the password.
		if strings.HasPrefix(rest, "[") {
			return 0, 0, false // an IPv6 address
		}
		if at = strings.LastIndexByte(rest, '@'); at < 0 || colon < 0 || redactReNumber.MatchString(rest[colon+1:host]) {
			return 0, 0, false
		}
	}
	if colon >= 0 && colon < at {
		return colon + 1, at, colon+1 < at
	}
	// https://TOKEN@host has no user name.
	return 0, at, at >= 20 || redactIsToken(rest[:at]) && at >= 12
}

// redactPairs hides the values whose key looks like a credential:
// key=value, key: value, "key":"value", --key value.
func redactPairs(s string) string {
	type span struct{ from, to int }
	var spans []span
	hide := func(from, to int) {
		if to > from {
			spans = append(spans, span{from, to})
		}
	}
	for pos := 0; pos < len(s); {
		m := redactReKeySep.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			break
		}
		kFrom, kTo, vFrom := pos+m[2], pos+m[3], pos+m[5]
		pos = vFrom
		k := redactPairKey(s, kFrom, kTo)
		if k == credNone {
			continue
		}
		from, to := redactRange(s, kFrom, vFrom, s[kTo:vFrom], k)
		if redactReNumber.MatchString(s[from:to]) && redactPlural(s[kFrom:kTo]) {
			continue // max_tokens=4096
		}
		hide(from, to)
		pos = max(pos, to)
	}
	for pos := 0; pos < len(s); {
		m := redactReFlag.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			break
		}
		kFrom, kTo, vFrom := pos+m[2], pos+m[3], pos+m[1]
		// The space after this flag can also be the space before the next
		// one, so the search goes on from the end of the name.
		pos = kTo
		k := credentialKey(s[kFrom:kTo])
		if k == credNone || vFrom >= len(s) || s[vFrom] == '-' {
			continue
		}
		from, to := redactRange(s, kFrom, vFrom, " ", k)
		if v := s[from:to]; redactFlagWords[strings.ToLower(v)] || redactReNumber.MatchString(v) && redactPlural(s[kFrom:kTo]) {
			continue // "the --token flag"
		}
		hide(from, to)
	}
	for _, m := range redactReNameValue.FindAllStringSubmatchIndex(s, -1) {
		if k := credentialKey(s[m[2]:m[3]]); k != credNone {
			hide(redactRange(s, m[2], m[1], "=", k))
		}
	}
	if len(spans) == 0 {
		return s
	}
	// The three searches can find the same value. Merge the spans.
	covered := make([]bool, len(s))
	for _, sp := range spans {
		for i := sp.from; i < sp.to; i++ {
			covered[i] = true
		}
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && covered[j] == covered[i] {
			j++
		}
		if covered[i] {
			b.WriteString(redactedText)
		} else {
			b.WriteString(s[i:j])
		}
		i = j
	}
	return b.String()
}

// The classes of a key. The words of a password can be normal words, and a
// token is always a random text.
type credClass int

const (
	credNone credClass = iota
	credPassword
	credToken
	// credAuth is a weak class: the value is hidden only if it looks like a
	// token ("auth": "dXNlcjpwYXNz").
	credAuth
)

// redactPairKey classifies the key s[from:to]. It also reads the word before the
// key ("api key: ...").
func redactPairKey(s string, from, to int) credClass {
	key := s[from:to]
	// A path in an error message: "/var/run/secrets/.../token: no such file".
	if from > 0 && s[from-1] == '/' {
		start := from
		for start > 0 && !strings.ContainsRune(" \t\r\n\"'=,(", rune(s[start-1])) {
			start--
		}
		word := s[start:from]
		if strings.ContainsAny(word[:1], "/~.") || strings.Contains(word, "://") {
			return credNone
		}
		// The name of an image and its tag: registry/token-service:1.2.
		if to+1 < len(s) && s[to] == ':' && s[to+1] != ' ' {
			return credNone
		}
	}
	if k := credentialKey(key); k != credNone {
		return k
	}
	l := strings.ToLower(key)
	if (l == "key" || l == "string") && from > 1 && s[from-1] == ' ' {
		start := from - 1
		for start > 0 && (s[start-1] >= 'a' && s[start-1] <= 'z' || s[start-1] >= 'A' && s[start-1] <= 'Z') {
			start--
		}
		before := strings.ToLower(s[start : from-1])
		// "non-existent secret key: tls.crt" is a normal event.
		if before != "secret" {
			return credentialKey(before + "_" + l)
		}
		return credAuth
	}
	return credNone
}

// redactRange returns the part of s that must be hidden for a key at key
// and a value at from. The two numbers are equal if the value is not a
// credential.
func redactRange(s string, key, from int, sep string, class credClass) (int, int) {
	rest := s[from:]
	none := func() (int, int) { return from, from }
	line := rest
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		line = rest[:i]
	}
	if strings.TrimSpace(line) == "" || strings.HasPrefix(rest, redactedText) || strings.HasPrefix(rest, "["+redactedText) {
		return none()
	}
	// A quoted value, also in JSON inside of a JSON string: \"value\".
	n := 0
	for n < len(rest) && rest[n] == '\\' {
		n++
	}
	if n < len(rest) && (rest[n] == '"' || rest[n] == '\'') {
		from += n + 1
		body := redactQuoted(rest[n+1:], rest[n], n)
		if i := strings.IndexByte(body, '\n'); i >= 0 && strings.Contains(sep, "=") {
			body = body[:i] // The closing quote is missing.
		}
		if redactKeeps(body, class) || class == credAuth && !redactIsToken(body) {
			return none()
		}
		return from, from + len(body)
	}
	switch rest[0] {
	case '{':
		return none()
	case '[':
		if i := strings.IndexByte(rest, ']'); i > 0 && !strings.Contains(rest[:i], "{") {
			return from + 1, from + i
		}
		return none()
	case '|', '>':
		if t := strings.TrimSpace(line); strings.HasPrefix(sep, ":") && len(t) <= 3 {
			return redactBlock(s, key, from+len(line))
		}
	}

	word := redactPlainEnd(rest)
	if redactKeeps(word, class) || class == credAuth && !redactIsToken(word) {
		return none()
	}
	sentence := strings.HasSuffix(sep, " ") && !strings.Contains(sep, "=")
	if sentence && redactProseWords[strings.ToLower(strings.TrimRight(word, ".,:;!"))] {
		return none() // "token: is expired"
	}
	if strings.Contains(sep, ":") && !strings.Contains(sep, "=") {
		before := strings.TrimRight(s[strings.LastIndexByte(s[:key], '\n')+1:key], " \t\"'\\")
		more := strings.TrimSpace(line[min(len(word), len(line)):])
		if before == "" || before == "-" {
			// A line of a YAML file. A password can have spaces.
			if class == credPassword {
				return from, from + len(strings.TrimRight(line, " \t\r"))
			}
		} else if class == credToken && sentence && !redactIsToken(word) && more != "" && redactIsLetter(before[len(before)-1]) && !strings.ContainsAny(more[:1], ",;)}]") {
			// "failed to fetch token: serviceaccounts "x" not found"
			return none()
		}
	}
	return from, from + len(word)
}

// redactQuoted returns the text up to the quote that closes it. escapes is
// the number of backslashes before the first quote. Without a closing quote,
// it returns the rest of the line.
func redactQuoted(s string, quote byte, escapes int) string {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			n := 0
			for i+n < len(s) && s[i+n] == '\\' {
				n++
			}
			switch {
			case i+n >= len(s) || s[i+n] != quote:
				i += n - 1
			case escapes > 0 && n <= escapes:
				return s[:i]
			case escapes == 0 && n%2 == 0:
				return s[:i+n]
			default:
				i += n // a quote inside of the value
			}
		case quote:
			if quote == '\'' && i+1 < len(s) && s[i+1] == '\'' {
				i++ // YAML writes a quote in quotes as two quotes.
				continue
			}
			return s[:i]
		}
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// redactPlainEnd returns the value without quotes at the start of s.
func redactPlainEnd(s string) string {
	end := len(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '"' {
			end = i
			break
		}
		if (c == ';' || c == '&' || c == ',') && redactReNextPair.MatchString(s[i:min(len(s), i+80)]) {
			end = i
			break
		}
	}
	v := s[:end]
	if redactReReference.MatchString(v) {
		return v
	}
	return strings.TrimRight(v, `,;)}]'\`)
}

// redactBlock returns the lines of a YAML block ("key: |") after pos.
func redactBlock(s string, key, pos int) (int, int) {
	start := strings.LastIndexByte(s[:key], '\n') + 1
	indent := func(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }
	base := indent(s[start:])
	if pos >= len(s) {
		return pos, pos
	}
	from := pos + 1
	end := from
	for end < len(s) {
		next := strings.IndexByte(s[end:], '\n')
		line := s[end:]
		if next >= 0 {
			line = s[end : end+next]
		}
		if strings.TrimSpace(line) != "" && indent(line) <= base {
			break
		}
		if next < 0 {
			end = len(s)
			break
		}
		end += next + 1
	}
	for end > from && (s[end-1] == '\n' || s[end-1] == ' ') {
		end--
	}
	from += min(indent(s[from:]), end-from)
	return from, end
}

// redactKeeps tells that a value of a credential key is not a credential.
func redactKeeps(v string, class credClass) bool {
	switch strings.ToLower(v) {
	case "", "true", "false", "null", "nil", "none", "~", "yes", "no", "on", "off", "enabled", "disabled", "required", "optional", "{}", "[]":
		return true
	}
	if redactReReference.MatchString(v) {
		return true
	}
	// A path to a file is useful and not secret: --client-key=/etc/tls.key.
	// The name of a Secret in a structured log: secret="shop/tls".
	return class == credToken && (redactRePath.MatchString(v) && !redactIsMixed(v) || redactReObjectRef.MatchString(v) && !redactHasDigit(v))
}

var (
	// The first words of a sentence after "token:".
	redactProseWords = redactWords(`not is was are has have had must cannot could couldn't can't did does doesn't failed failure
		missing expired invalid error errors unauthorized unknown unable denied malformed no exec permission`)
	redactFlagWords = redactWords(`flag flags option options argument arguments parameter is or and to from for in with must`)

	// Parts of a word that make a key a credential.
	credPasswordParts = []string{"password", "passwd", "passphrase", "passcode"}
	credTokenParts    = []string{"secret", "token", "apikey", "accesskey", "privatekey", "credential", "connectionstring", "masterkey", "encryptionkey", "signingkey", "authkey"}
	credWords         = redactWords(`pwd pass pw creds cred dsn jwt requirepass masterauth connstr`)
	// The word before "key".
	redactKeyKinds = redactWords(`api access private encryption signing master account shared auth license ssh hmac aes webhook client
		deploy storage service crypto cipher decryption session`)
	// The last word of a key that tells something about a credential, but
	// does not have it: secretName, tokenPath, passwordPolicy.
	redactMetaWords = redactWords(`name names ref refs reference references path paths file files filename dir directory mount mounts
		type types kind namespace namespaces class provider providers store stores policy ttl expiry expiration expires expire
		exp seconds minutes hours days duration age lifetime count counts limit limits size length len min max version status
		state phase enabled disabled required created updated valid url uri endpoint issuer issuers audience audiences review
		reviews request requests controller manager operator rotation rotator sync syncer volume volumes service server webhook
		reset error errors reason usage budget reader writer lister generator stdin algorithm alg format encoding selector label
		labels index used total rate message msg agent driver plugin method mode source target scope scopes hint prompt field
		column template annotation annotations injector refresh interval`)
)

func redactWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// credentialKey tells if the value of a key is a credential.
func credentialKey(key string) credClass {
	words := redactKeyWords(key)
	if len(words) == 0 {
		return credNone
	}
	last := words[len(words)-1]
	if redactMetaWords[last] {
		return credNone
	}
	class := credNone
	for i, w := range words {
		if strings.Contains(w, "tokeniz") || strings.Contains(w, "tokenis") {
			continue
		}
		for _, p := range credPasswordParts {
			if strings.Contains(w, p) {
				return credPassword
			}
		}
		for _, p := range credTokenParts {
			if strings.Contains(w, p) {
				class = credToken
			}
		}
		switch {
		case w == "pass" || w == "pwd" || w == "pw" || w == "requirepass" || w == "masterauth":
			return credPassword
		case credWords[w]:
			class = credToken
		case w == "pat" && i > 0 && i == len(words)-1:
			class = credToken
		case (w == "key" || w == "keys") && i > 0 && (redactKeyKinds[words[i-1]] || words[i-1] == "secret"):
			class = credToken
		case (w == "string" || w == "str") && i > 0 && (words[i-1] == "connection" || words[i-1] == "conn"):
			return credPassword
		}
	}
	if class == credNone && last == "auth" {
		return credAuth
	}
	return class
}

// redactPlural: "max_tokens=4096" is a number of tokens.
func redactPlural(key string) bool {
	words := redactKeyWords(key)
	return len(words) > 0 && strings.HasSuffix(words[len(words)-1], "s")
}

// redactKeyWords splits a key into lower-case words: DB_PASSWORD, dbPassword and
// db.password-2 give "db" and "password".
func redactKeyWords(key string) []string {
	var out []string
	rs := []rune(key)
	start := 0
	add := func(end int) {
		w := strings.TrimRight(strings.ToLower(string(rs[start:end])), "0123456789")
		if w != "" {
			out = append(out, w)
		}
	}
	for i, r := range rs {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			add(i)
			start = i + 1
		case i > start && unicode.IsUpper(r) && (unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1]) && unicode.IsUpper(rs[i-1])):
			add(i)
			start = i
		}
	}
	if start < len(rs) {
		add(len(rs))
	}
	return out
}

func redactIsLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

func redactHasUpper(s string) bool { return strings.IndexFunc(s, unicode.IsUpper) >= 0 }
func redactHasDigit(s string) bool { return strings.ContainsAny(s, "0123456789") }

// redactIsToken tells that a word is not a word of a language: it has a
// digit, or a capital letter after a small letter.
func redactIsToken(s string) bool {
	if redactHasDigit(s) || strings.ContainsAny(s, "=+$!%^*") {
		return true
	}
	for i := 1; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' && s[i-1] >= 'a' && s[i-1] <= 'z' {
			return true
		}
	}
	return false
}

// redactIsMixed tells that a long text is probably base64: it has many capital
// letters, small letters and digits. The digest of an image (hex), a UID
// and the name of an object do not have this mix.
func redactIsMixed(s string) bool {
	var upper, lower, digit int
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'A' && c <= 'Z':
			upper++
		case c >= 'a' && c <= 'z':
			lower++
		case c >= '0' && c <= '9':
			digit++
		}
	}
	return len(s) >= 30 && upper*8 >= len(s) && lower*8 >= len(s) && digit*25 >= len(s)
}

// redactObject hides the credentials of one Kubernetes object, or of a list
// of objects. It changes obj.
func redactObject(obj map[string]any) { redactMap(obj, "") }

// redactMap hides the credentials of a map. kind is the kind of the object
// if the object does not have it: the items of a SecretList have no kind.
func redactMap(m map[string]any, kind string) {
	if k, ok := m["kind"].(string); ok && k != "" {
		kind = k
	}
	if md, ok := m["metadata"].(map[string]any); ok {
		delete(md, "managedFields")
		if ann, ok := md["annotations"].(map[string]any); ok {
			for k := range ann {
				if redactIsApplied(k) {
					delete(ann, k)
				}
			}
			if len(ann) == 0 {
				delete(md, "annotations")
			}
		}
	}
	done := map[string]bool{}
	switch kind {
	case "Secret":
		for _, f := range []string{"data", "stringData"} {
			if v, ok := m[f]; ok {
				m[f] = redactData(v, false)
				done[f] = true
			}
		}
	case "ConfigMap":
		for _, f := range []string{"data", "binaryData"} {
			if v, ok := m[f]; ok {
				m[f] = redactData(v, true)
				done[f] = true
			}
		}
	case "Table":
		redactTableObject(m)
		done["rows"] = true
	}
	if items, ok := m["items"].([]any); ok && strings.HasSuffix(kind, "List") {
		for _, it := range items {
			if o, ok := it.(map[string]any); ok {
				redactMap(o, strings.TrimSuffix(kind, "List"))
			}
		}
		done["items"] = true
	}
	// A pair of a name and a value: an HTTP header of a probe, a parameter.
	for _, n := range []string{"name", "key"} {
		name, ok := m[n].(string)
		if !ok {
			continue
		}
		if v, ok := m["value"].(string); ok && v != "" && !redactReReference.MatchString(v) {
			l := strings.ToLower(name)
			if credentialKey(redactKeyName(name)) != credNone || strings.HasSuffix(l, "authorization") || strings.HasSuffix(l, "cookie") {
				m["value"] = redactedText
				done["value"] = true
			}
		}
	}
	for k, v := range m {
		if !done[k] {
			m[k] = redactValue(k, v)
		}
	}
}

func redactKeyName(key string) string { return key[strings.LastIndexByte(key, '/')+1:] }

// redactIsApplied tells that an annotation has a copy of the whole object,
// which can have the values that the object itself hides.
func redactIsApplied(key string) bool {
	return strings.Contains(key, "last-applied") || strings.Contains(key, "last-handled") ||
		key == "kapp.k14s.io/original" || key == "objectset.rio.cattle.io/applied"
}

// redactData replaces the values of a Secret or a ConfigMap. The keys stay.
func redactData(v any, size bool) any {
	d, ok := v.(map[string]any)
	if !ok {
		if v == nil {
			return nil
		}
		return "(hidden)"
	}
	for k, v := range d {
		s, _ := v.(string)
		switch {
		case s == "":
			d[k] = "(empty)"
		case size:
			d[k] = fmt.Sprintf("(hidden, %d characters)", utf8.RuneCountInString(s))
		default:
			d[k] = "(hidden)"
		}
	}
	return d
}

// redactIsEnvKey tells that a field has env variables, also in custom resources.
func redactIsEnvKey(key string) bool {
	switch strings.ToLower(key) {
	case "env", "envs", "envvars", "environment", "extraenv", "extraenvs", "extraenvvars", "additionalenv":
		return true
	}
	return false
}

func redactValue(key string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		if redactIsEnvKey(key) {
			for k, e := range v {
				switch e := e.(type) {
				case map[string]any, []any:
					v[k] = redactValue(k, e)
				default:
					v[k] = redactEnv(e)
				}
			}
			return v
		}
		redactMap(v, "")
		return v
	case []any:
		if redactIsEnvKey(key) {
			for _, e := range v {
				if m, ok := e.(map[string]any); ok {
					if val, ok := m["value"]; ok {
						m["value"] = redactEnv(val)
					}
				}
			}
		}
		class := credentialKey(redactKeyName(key))
		next := false // the element before was a flag that takes a credential
		auth := false // the element before was "--auth": user:password or a name
		prog := ""    // the first word: a program such as redis-cli
		for i, e := range v {
			s, ok := e.(string)
			if !ok {
				v[i] = redactValue("", e)
				next = false
				continue
			}
			if i == 0 {
				prog = redactKeyName(s)
			}
			switch {
			case next && !strings.HasPrefix(s, "-") || class == credPassword || class == credToken:
				v[i] = redactedText
				next, auth = false, false
			case auth && strings.Contains(s, ":") && !strings.Contains(s, "://"):
				v[i] = redactedText
				auth = false
			case i > 0 && (v[i-1] == "-u" || v[i-1] == "--user") && strings.Contains(s, ":"):
				v[i] = strings.TrimPrefix(redactText("curl -u "+s), "curl -u ")
			case strings.HasPrefix(prog, "my") && strings.HasPrefix(s, "-p") && len(s) > 2:
				v[i] = "-p" + redactedText
			default:
				v[i] = redactString(s)
				flag := strings.TrimLeft(s, "-")
				k := credentialKey(flag)
				auth = len(flag) < len(s) && k == credAuth
				next = len(flag) < len(s) && !strings.ContainsAny(s, "= \n") && k != credNone && k != credAuth ||
					s == "-a" && strings.HasSuffix(prog, "-cli") || s == "-p" && prog == "sshpass"
			}
		}
		return v
	case string:
		class := credentialKey(redactKeyName(key))
		if class == credPassword || class == credToken || class == credAuth && redactIsToken(v) {
			if redactKeeps(v, class) {
				return v
			}
			return redactedText
		}
		return redactString(v)
	case nil, bool:
		return v
	default:
		// A number.
		if class := credentialKey(redactKeyName(key)); class != credNone && !redactPlural(key) {
			return redactedText
		}
		return v
	}
}

// redactEnv hides the literal value of an env variable. A reference to
// another variable, $(POD_IP), stays.
func redactEnv(v any) any {
	s, ok := v.(string)
	if v == nil || ok && (s == "" || redactReReference.MatchString(s)) {
		return v
	}
	return redactedText
}

// redactString hides the credentials of one string of an object. A string
// with JSON is read as an object: it can have a complete manifest.
func redactString(s string) string {
	if t := strings.TrimSpace(s); len(t) > 1 && (t[0] == '{' && t[len(t)-1] == '}' || t[0] == '[' && t[len(t)-1] == ']') {
		var v any
		dec := json.NewDecoder(strings.NewReader(t))
		dec.UseNumber()
		if dec.Decode(&v) == nil && !dec.More() {
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			if enc.Encode(redactValue("", v)) == nil {
				return strings.TrimSpace(b.String())
			}
		}
	}
	return redactText(s)
}

// redactTableObject hides the credentials of a table of the API server.
func redactTableObject(t map[string]any) {
	var cols []string
	defs, _ := t["columnDefinitions"].([]any)
	for _, d := range defs {
		m, _ := d.(map[string]any)
		name, _ := m["name"].(string)
		cols = append(cols, name)
	}
	rows, _ := t["rows"].([]any)
	for _, r := range rows {
		row, _ := r.(map[string]any)
		cells, _ := row["cells"].([]any)
		for i := range cells {
			col := ""
			if i < len(cols) {
				col = cols[i]
			}
			cells[i] = redactCell(col, cells[i])
		}
		if o, ok := row["object"].(map[string]any); ok {
			redactMap(o, "")
		}
	}
}

// redactCell hides a cell of a table. A custom resource can print a field
// with a credential. By custom, a column with the name "Secret" has the
// name of a Secret, not its value.
func redactCell(column string, v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	if l := strings.ToLower(column); l != "secret" && l != "secrets" {
		if class := credentialKey(column); class == credPassword || class == credToken {
			if redactKeeps(s, class) {
				return s
			}
			return redactedText
		}
	}
	return redactText(s)
}

// redactAttachment hides the credentials of a text that the user attached
// to a message. The text can be the YAML of an object, and its end can be
// missing.
func redactAttachment(s string) string {
	if !redactReManifest.MatchString(s) {
		return redactString(s)
	}
	text := strings.TrimRight(s, "…\n ")
	for range 12 {
		var docs []string
		ok := true
		for _, doc := range redactReYAMLDoc.Split(text, -1) {
			if strings.TrimSpace(doc) == "" {
				continue
			}
			var obj map[string]any
			if yaml.Unmarshal([]byte(doc), &obj) != nil {
				ok = false
				break
			}
			redactObject(obj)
			// The keys are in the order of the alphabet: the kind comes after
			// the data, and it can be in the part that was cut.
			if k, _ := obj["kind"].(string); k != "Secret" && k != "ConfigMap" {
				for _, f := range []string{"data", "stringData", "binaryData"} {
					if v, ok := obj[f]; ok {
						obj[f] = redactData(v, true)
					}
				}
			}
			b, err := yaml.Marshal(obj)
			if err != nil {
				ok = false
				break
			}
			docs = append(docs, string(b))
		}
		if ok {
			return strings.Join(docs, "---\n")
		}
		// The last line of a text that was cut can be incomplete.
		i := strings.LastIndexByte(text, '\n')
		if i < 0 {
			break
		}
		text = text[:i]
	}
	return "(hidden: this object could not be checked for credentials)"
}

var (
	redactReManifest = regexp.MustCompile(`(?m)^\s*\{?\s*"?apiVersion"?\s*:\s*\S`)
	redactReYAMLDoc  = regexp.MustCompile(`(?m)^---[ \t]*$`)
)
