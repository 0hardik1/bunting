package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

// Fake credentials, put together at run time: a scanner of the repository
// must not find something that looks like a real token.
var (
	fakeJWT    = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9" + ".eyJzdWIiOiIxMjM0NTY3ODkwIn0." + "dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"
	fakeAWS    = "AKIA" + "IOSFODNN7EXAMPLE"
	fakeAWSKey = "wJalrXUtnFEMI/K7MDENG/" + "bPxRfiCYEXAMPLEKEY"
	fakeGitHub = "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"
	fakePEM    = "-----BEGIN RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA0Z3VS5JJcds3xfn\nabcDEF123\n-----END RSA PRIVATE KEY-----"
)

func TestRedactTextHides(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// Whole blocks and tokens with a known form.
		{"key:\n" + fakePEM + "\ndone", "key:\n[hidden]\ndone"},
		{"cut -----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0\nabc", "cut [hidden]"},
		{"got " + fakeJWT + " from the server", "got [hidden] from the server"},
		{"id " + fakeAWS + " used", "id [hidden] used"},
		{fakeAWS + ":" + fakeAWSKey, "[hidden]"},
		{"clone https://" + fakeGitHub + "@github.com/a/b", "clone https://[hidden]@github.com/a/b"},
		{"pat github_" + "pat_11ABCDEFG0abcdefghijkl_mnop", "pat [hidden]"},
		{"slack xox" + "b-123456789012-abcdefGHIJ", "slack [hidden]"},
		{"use sk-" + "ant-api03-AbCdEf0123456789abcdef", "use [hidden]"},
		{"gitlab glpat" + "-abcDEF123456ghiJKL78", "gitlab [hidden]"},
		{"maps AIza" + "SyA1234567890abcdefghijklmnopqrstuv", "maps [hidden]"},
		{"post https://hooks.slack.com/services/T00/B00/XXyy failed", "post https://hooks.slack.com/services/[hidden] failed"},

		// Headers.
		{"Authorization: Bearer abcdef", "Authorization: Bearer [hidden]"},
		{`curl -H "Authorization: Basic dXNlcjpwYXNz" http://x`, `curl -H "Authorization: Basic [hidden]" http://x`},
		{`{"Authorization":"Bearer a.b.c","path":"/x"}`, `{"Authorization":"Bearer [hidden]","path":"/x"}`},
		{"sent bearer 0123abcdef to it", "sent bearer [hidden] to it"},
		{"Cookie: session=abc; b=c", "Cookie: [hidden]"},
		{"X-Api-Key: abc123", "X-Api-Key: [hidden]"},

		// URLs.
		{"connecting to postgres://shop:s3cr3t-pass@orders-db:5432/shop", "connecting to postgres://shop:[hidden]@orders-db:5432/shop"},
		{"redis://:pw@cache:6379/0", "redis://:[hidden]@cache:6379/0"},
		{"postgres://u:p@ss@h/db", "postgres://u:[hidden]@h/db"},
		{"postgres://u:pa/ss@h/db", "postgres://u:[hidden]@h/db"},
		{"amqp://a:b1@h1,amqp://c:d1@h2", "amqp://a:[hidden]@h1,amqp://c:[hidden]@h2"},
		{"dsn root:hunter2@tcp(db:3306)/shop", "dsn root:[hidden]@tcp(db:3306)/shop"},
		{"host root:hunter2@db:3306 down", "host root:[hidden]@db:3306 down"},
		{"GET /x?sig=ab%2Bcd&se=2026", "GET /x?sig=[hidden]&se=2026"},
		{"GET /x?token=abc&page=2 200", "GET /x?token=[hidden]&page=2 200"},

		// Pairs.
		{"password=hunter2", "password=[hidden]"},
		{"DB_PASSWORD=hunter2 LOG_LEVEL=debug", "DB_PASSWORD=[hidden] LOG_LEVEL=debug"},
		{"PGPASSWORD=hunter2 psql -h db", "PGPASSWORD=[hidden] psql -h db"},
		{"db_password: another-fake-secret\nregion: eu\n", "db_password: [hidden]\nregion: eu\n"},
		{"  password: correct horse battery\n  user: bob", "  password: [hidden]\n  user: bob"},
		{"- client_secret: 'a''b c'", "- client_secret: '[hidden]'"},
		{`{"password":"hunter2","user":"bob"}`, `{"password":"[hidden]","user":"bob"}`},
		{`{"apiKey": "a\"b c", "n": 1}`, `{"apiKey": "[hidden]", "n": 1}`},
		{`body="{\"token\":\"abc\",\"n\":1}"`, `body="{\"token\":\"[hidden]\",\"n\":1}"`},
		{`x="{\"token\":\"a\\\"b\",\"n\":1}"`, `x="{\"token\":\"[hidden]\",\"n\":1}"`},
		{`{password: abc, user: bob}`, `{password: [hidden], user: bob}`},
		{"Server=db;User Id=sa;Password=a;b!c;Database=x", "Server=db;User Id=sa;Password=[hidden];Database=x"},
		{"AccountName=x;AccountKey=abc+/==;EndpointSuffix=y", "AccountName=x;AccountKey=[hidden];EndpointSuffix=y"},
		{"connection string: Server=x", "connection string: [hidden]"},
		{"the api key: abc123 is used", "the api key: [hidden] is used"},
		{"aws_secret_access_key = " + fakeAWSKey, "aws_secret_access_key = [hidden]"},
		{"level=info token=abcdef user=bob", "level=info token=[hidden] user=bob"},
		{"login failed, password: hunter2 for bob", "login failed, password: [hidden] for bob"},
		{"login with token: abc123 for bob", "login with token: [hidden] for bob"},
		{"using token: abcdef", "using token: [hidden]"},
		{"{Name:db Password:hunter2 Host:x}", "{Name:db Password:[hidden] Host:x}"},
		{"private_key: |\n  line one\n  line two\nnext: 1", "private_key: |\n  [hidden]\nnext: 1"},
		{"tokens: [abc, def]", "tokens: [[hidden]]"},
		{"password: 12345", "password: [hidden]"},

		// Command lines.
		{"app --password hunter2 --port 80", "app --password [hidden] --port 80"},
		{"app --verbose --token abc --db-password=x --port 80", "app --verbose --token [hidden] --db-password=[hidden] --port 80"},
		{"mysql -u root -phunter2 -h db", "mysql -u root -p[hidden] -h db"},
		{"curl -u bob:hunter2 http://x", "curl -u bob:[hidden] http://x"},
		{"redis-cli -h c -a hunter2 ping", "redis-cli -h c -a [hidden] ping"},

		// A manifest as text.
		{"- name: DB_PASSWORD\n  value: hunter2\n- name: LOG\n  value: debug", "- name: DB_PASSWORD\n  value: [hidden]\n- name: LOG\n  value: debug"},
		{`[{"name":"DB_PASSWORD","value":"hunter2"},{"name":"LOG","value":"debug"}]`, `[{"name":"DB_PASSWORD","value":"[hidden]"},{"name":"LOG","value":"debug"}]`},
		{`{\"name\":\"API_TOKEN\",\"value\":\"hunter2\"}`, `{\"name\":\"API_TOKEN\",\"value\":\"[hidden]\"}`},
	} {
		if got := redactText(c.in); got != c.want {
			t.Errorf("redactText(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
		if got := redactText(redactText(c.in)); got != redactText(c.in) {
			t.Errorf("a second redactText changed the text: %q", got)
		}
	}
}

func TestRedactTextKeeps(t *testing.T) {
	for _, s := range []string{
		"",
		"secret not found",
		`secret "shop-tls" not found`,
		`Error: secret "db-password" not found`,
		`MountVolume.SetUp failed for volume "tls" : secret "shop-tls" not found`,
		"references non-existent secret key: tls.crt",
		"Error: couldn't find key password in Secret shop/db",
		"secretName: shop-tls",
		"  secretKeyRef: {name: db, key: password}",
		"tokenExpirationSeconds: 3607",
		"automountServiceAccountToken: false",
		"passwordPolicy: strict",
		"the tokens are used in a sentence, and the password is not here",
		"used 120 tokens for the answer",
		"max_tokens=4096 prompt_tokens: 12",
		"open /var/run/secrets/kubernetes.io/serviceaccount/token: no such file or directory",
		`failed to fetch token: serviceaccounts "x" not found`,
		"invalid bearer token: token is expired",
		"token: is not valid",
		"FATAL: password authentication failed for user \"shop\"",
		"Basic authentication is required, Bearer authentication is not on",
		"--tls-private-key-file=/etc/kubernetes/pki/apiserver.key --client-ca-file=/etc/kubernetes/pki/ca.crt",
		"--service-account-key-file=/etc/kubernetes/pki/sa.pub --use-service-account-credentials=true",
		"--client-key /etc/ssl/tls.key",
		"the --token flag is deprecated",
		"password: $(DB_PASSWORD) token=${TOKEN}",
		"nginx:1.25@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"registry.example.com/team/token-service:1.4.2",
		`Failed to pull image "registry.k8s.io/pause:does-not-exist": rpc error: code = NotFound`,
		"http://orders-db:5432/x?user=a@b",
		"https://api.example.com:6443/apis/apps/v1/namespaces/shop/deployments",
		"dial tcp 10.0.0.1:443: connect: connection refused",
		"Back-off restarting failed container api in pod api-b4b7d7974-8647b_shop(0f3c1a52-7f0e-4b0e-9a55-1d2f3a4b5c6d)",
		"0/2 nodes are available: 2 Insufficient memory. preemption: 0/2 nodes are available",
		"run as 1000:1000 -u 1000:1000 now",
		"redis-cli -h c -p 6379 ping",
		"kubectl --context kind -n shop get secret db -o yaml",
		`klog "Failed" secret="shop/shop-tls" err="x"`,
		"the sk-worker-deployment-5d95cf4cb9-hwmxx pod",
		"primary key: id, cache key: abc",
		"author: bob authority: x",
		"2026-12-23T20:30:35.123456789Z level=info msg=\"started\" port=8080",
	} {
		if got := redactText(s); got != s {
			t.Errorf("redactText changed a normal text\n in  %q\n got %q", s, got)
		}
	}
}

// A long log must not take long: the text goes through many patterns.
func TestRedactTextIsFast(t *testing.T) {
	line := `2026-12-23T20:30:35Z level=info msg="request done" path=/api/v1/orders?id=12 token=abc user=bob` + "\n"
	got := redactText(strings.Repeat(line, 5000))
	if strings.Contains(got, "token=abc") || strings.Count(got, "\n") != 5000 {
		t.Error("the log is not complete, or it has the token")
	}
}

func parseYAML(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func toYAML(t *testing.T, v any) string {
	t.Helper()
	b, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRedactObjectSecretAndConfigMap(t *testing.T) {
	list := parseYAML(t, `
kind: List
apiVersion: v1
items:
- kind: Secret
  metadata: {name: db, managedFields: [{manager: x}], annotations: {kubectl.kubernetes.io/last-applied-configuration: '{"data":{"p":"aHVudGVyMg=="}}'}}
  type: Opaque
  data: {password: aHVudGVyMg==, empty: ""}
  stringData: {user: hunter2}
- kind: ConfigMap
  metadata: {name: app, annotations: {note: keep}}
  data: {config.yaml: "db_password: hunter2\n", region: hunter2}
  binaryData: {logo: aHVudGVyMg==}
`)
	redactObject(list)
	got := toYAML(t, list)
	for _, bad := range []string{"hunter2", "aHVudGVyMg", "managedFields", "last-applied"} {
		if strings.Contains(got, bad) {
			t.Errorf("the list still has %q:\n%s", bad, got)
		}
	}
	for _, want := range []string{"password: (hidden)", "empty: (empty)", "user: (hidden)", "config.yaml: (hidden, 21 characters)", "region: (hidden, 7 characters)", "note: keep", "name: db", "type: Opaque"} {
		if !strings.Contains(got, want) {
			t.Errorf("the list does not have %q:\n%s", want, got)
		}
	}

	// The items of a typed list have no kind.
	typed := parseYAML(t, `
kind: SecretList
items:
- metadata: {name: db}
  data: {password: aHVudGVyMg==}
`)
	redactObject(typed)
	if got := toYAML(t, typed); strings.Contains(got, "aHVudGVyMg") || !strings.Contains(got, "name: db") {
		t.Errorf("wrong list of secrets:\n%s", got)
	}
}

func TestRedactObjectWorkload(t *testing.T) {
	src := `
apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: shop
  labels: {app: api, pod-template-hash: b4b7d7974}
  annotations:
    deployment.kubernetes.io/revision: "3"
    example.com/api-token: hunter2
    example.com/copy: '{"spec":{"env":[{"name":"X","value":"hunter2"}]}}'
spec:
  replicas: 2
  template:
    spec:
      automountServiceAccountToken: false
      imagePullSecrets: [{name: regcred}]
      initContainers:
      - name: init
        env: [{name: MODE, value: hunter2}]
      containers:
      - name: api
        image: nginx:1.25@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
        command: [sh, -c, "run postgres://shop:hunter2@db:5432/shop"]
        args: [--password, hunter2, --port, "80", --token=hunter2]
        env:
        - {name: LOG_LEVEL, value: hunter2}
        - {name: EMPTY, value: ""}
        - {name: ADDR, value: $(POD_IP)}
        - name: DB_PASSWORD
          valueFrom: {secretKeyRef: {name: db, key: password}}
        envFrom: [{secretRef: {name: more}}]
        livenessProbe:
          httpGet: {path: /healthz, port: 80, httpHeaders: [{name: Authorization, value: hunter2}, {name: X-Mode, value: probe}]}
        resources: {limits: {memory: 24Mi, cpu: 100m}}
        volumeMounts: [{name: token, mountPath: /var/run/secrets/token}]
      volumes:
      - name: tls
        secret: {secretName: shop-tls, defaultMode: 420}
      - name: token
        projected: {sources: [{serviceAccountToken: {path: token, expirationSeconds: 3607}}]}
`
	obj := parseYAML(t, src)
	redactObject(obj)
	got := toYAML(t, obj)
	if strings.Contains(got, "hunter2") {
		t.Errorf("a value is not hidden:\n%s", got)
	}
	// Nothing else changed.
	want := parseYAML(t, strings.NewReplacer(
		"api-token: hunter2", "api-token: '[hidden]'",
		`"value":"hunter2"`, `"value":"[hidden]"`,
		"value: hunter2", "value: '[hidden]'",
		"shop:hunter2@", "shop:[hidden]@",
		"--password, hunter2", "--password, '[hidden]'",
		"--token=hunter2", "'--token=[hidden]'",
	).Replace(src))
	if !reflect.DeepEqual(obj, want) {
		t.Errorf("wrong object\n got:\n%s\nwant:\n%s", got, toYAML(t, want))
	}
}

func TestRedactObjectCustomResource(t *testing.T) {
	obj := parseYAML(t, `
apiVersion: example.com/v1
kind: Database
metadata: {name: db}
spec:
  adminPassword: hunter2
  pin: 1234
  dbPassword: 1234
  credentials: {username: bob, password: hunter2}
  secretName: db-secret
  environment: {MODE: hunter2, LEVEL: 7}
  helmValues: |
    image: x
    db:
      password: hunter2
  parameters: [{name: root-password, value: hunter2}, {name: size, value: small}]
  tokens: [hunter2]
  template:
    kind: Secret
    stringData: {any: hunter2}
  mysql: [mysqladmin, -phunter2, ping]
  probe: [redis-cli, -a, hunter2, ping]
  check: [curl, -u, "bob:hunter2", "http://x"]
`)
	redactObject(obj)
	got := toYAML(t, obj)
	if strings.Contains(got, "hunter2") || strings.Contains(got, "dbPassword: 1234") {
		t.Errorf("a value is not hidden:\n%s", got)
	}
	for _, want := range []string{"pin: 1234", "username: bob", "secretName: db-secret", "image: x", "value: small", "bob:[hidden]", "- ping"} {
		if !strings.Contains(got, want) {
			t.Errorf("the object does not have %q:\n%s", want, got)
		}
	}
}

func TestRedactTable(t *testing.T) {
	var table map[string]any
	raw := `{"kind":"Table","columnDefinitions":[{"name":"Name"},{"name":"Password"},{"name":"Secret"},{"name":"Url"}],
		"rows":[{"cells":["db","hunter2","db-tls","https://a:hunter2@h"],"object":{"kind":"Secret","data":{"p":"hunter2"}}}]}`
	if err := json.Unmarshal([]byte(raw), &table); err != nil {
		t.Fatal(err)
	}
	redactObject(table)
	b, _ := json.Marshal(table)
	if strings.Contains(string(b), "hunter2") || !strings.Contains(string(b), `"db","[hidden]","db-tls","https://a:[hidden]@h"`) {
		t.Errorf("wrong table: %s", b)
	}
}

func TestRedactAttachment(t *testing.T) {
	cm := "apiVersion: v1\ndata:\n  a: hunter2\n  config.yaml: |\n    mode: hunter2\nkind: ConfigMap\nmetadata:\n  name: app\n"
	for name, in := range map[string]string{
		"complete":          cm,
		"without the kind":  cm[:strings.Index(cm, "kind:")],
		"cut in a value":    cm[:strings.Index(cm, "ConfigMap")] + "…",
		"cut in a quote":    "apiVersion: v1\ndata:\n  a: \"hunter2 and mo…",
		"two objects":       cm + "---\n" + cm,
		"env of a workload": "apiVersion: v1\nkind: Pod\nspec:\n  containers:\n  - env:\n    - name: MODE\n      value: hunter2\n    image: x\n",
		"json":              `{"apiVersion":"v1","kind":"ConfigMap","data":{"a":"hunter2"}}`,
		"log line":          "12:00 connect postgres://a:hunter2@h",
	} {
		got := redactAttachment(in)
		if strings.Contains(got, "hunter2") {
			t.Errorf("%s: a value is not hidden:\n%s", name, got)
		}
		if strings.TrimSpace(got) == "" {
			t.Errorf("%s: the text is empty", name)
		}
	}
	if s := "Pod api restarts\nReason: OOMKilled"; redactAttachment(s) != s {
		t.Errorf("a normal text changed: %q", redactAttachment(s))
	}
}
