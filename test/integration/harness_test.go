package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"holyarrs-declarative/internal/jsonx"
)

var (
	repoRoot string
	binary   string
	baseURL  string
	apiKey   string
	project  string
)

func TestMain(m *testing.M) {
	if os.Getenv("HADECL_INTEGRATION") != "1" {
		fmt.Println("integration tests skipped; set HADECL_INTEGRATION=1 with a HolyArrs from ./test/up.sh running")
		os.Exit(0)
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	repoRoot = filepath.Clean(filepath.Join(wd, "..", ".."))
	baseURL = envOr("HOLYARRS_TEST_URL", "http://127.0.0.1:6262")
	project = envOr("COMPOSE_PROJECT_NAME", "hadecl-test")
	keyBytes, err := os.ReadFile(filepath.Join(repoRoot, "test", "secrets", "holyarrs_api_key"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "run ./test/up.sh first:", err)
		os.Exit(1)
	}
	apiKey = strings.TrimSpace(string(keyBytes))
	dir, err := os.MkdirTemp("", "hadecl-bin")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binary = filepath.Join(dir, "holyarrs-declarative")
	build := exec.Command("go", "build", "-o", binary, "./cmd/holyarrs-declarative")
	build.Dir = repoRoot
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintln(os.Stderr, string(out))
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type result struct {
	Stdout string
	Stderr string
	Code   int
}

type env map[string]string

func runTool(t *testing.T, e env, args ...string) result {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Dir = repoRoot
	cmd.Env = os.Environ()
	for k, v := range e {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return result{Stdout: out.String(), Stderr: errb.String(), Code: code}
}

type report struct {
	Applied bool `json:"applied"`
	Changes []struct {
		Resource string   `json:"resource"`
		Key      string   `json:"key"`
		Op       string   `json:"op"`
		Details  []string `json:"details"`
		Drift    bool     `json:"drift"`
	} `json:"changes"`
	Warnings []string `json:"warnings"`
	Errors   []struct {
		Resource string `json:"resource"`
		Key      string `json:"key"`
		Message  string `json:"message"`
	} `json:"errors"`
}

func (r report) drift() int {
	n := 0
	for _, c := range r.Changes {
		if c.Drift {
			n++
		}
	}
	return n
}

func (r report) has(op, resource, key string) bool {
	for _, c := range r.Changes {
		if c.Op == op && c.Resource == resource && (key == "" || c.Key == key) {
			return true
		}
	}
	return false
}

func (r report) warned(substr string) bool {
	for _, w := range r.Warnings {
		if strings.Contains(w, substr) {
			return true
		}
	}
	return false
}

func decodeReport(t *testing.T, res result) report {
	t.Helper()
	var rep report
	if err := json.Unmarshal([]byte(res.Stdout), &rep); err != nil {
		t.Fatalf("not a JSON report: %v\nstdout: %s\nstderr: %s", err, res.Stdout, res.Stderr)
	}
	return rep
}

func writeConfig(t *testing.T, yaml string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	header := "holyarrs:\n  url: " + baseURL + "\n  apiKeyFile: " + filepath.Join(repoRoot, "test", "secrets", "holyarrs_api_key") + "\n"
	if err := os.WriteFile(path, []byte(header+yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeSecret(t *testing.T, value string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(path, []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func plan(t *testing.T, e env, cfg string) (report, int) {
	t.Helper()
	res := runTool(t, e, "plan", "-json", "-config", cfg)
	if res.Code == 1 && !strings.HasPrefix(strings.TrimSpace(res.Stdout), "{") {
		t.Fatalf("plan failed: %s", res.Stderr)
	}
	return decodeReport(t, res), res.Code
}

func apply(t *testing.T, e env, cfg string) report {
	t.Helper()
	res := runTool(t, e, "apply", "-json", "-config", cfg)
	rep := decodeReport(t, res)
	if res.Code != 0 {
		t.Fatalf("apply exited %d: %+v\n%s", res.Code, rep.Errors, res.Stderr)
	}
	return rep
}

func call(t *testing.T, method, path string, body string) (int, json.RawMessage) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, baseURL+"/api/v1"+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Api-Key", apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func getObject(t *testing.T, path string) jsonx.Object {
	t.Helper()
	code, raw := call(t, "GET", path, "")
	if code != 200 {
		t.Fatalf("GET %s: %d %s", path, code, raw)
	}
	o, err := jsonx.ParseObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func listItems(t *testing.T, path, key string) []jsonx.Object {
	t.Helper()
	root := getObject(t, path)
	arr, err := jsonx.ParseArray(root[key])
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	var out []jsonx.Object
	for _, a := range arr {
		o, err := jsonx.ParseObject(a)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, o)
	}
	return out
}

func findByName(t *testing.T, path, key, name string) jsonx.Object {
	t.Helper()
	for _, it := range listItems(t, path, key) {
		if jsonx.Scalar(it["name"]) == name {
			return it
		}
	}
	return nil
}

type collectionRef struct {
	path    string
	listKey string
}

var wipeable = []collectionRef{
	{"/outside-lists", "outside_lists"},
	{"/library-folders", "library_folders"},
	{"/downloaders", "downloaders"},
	{"/sources", "sources"},
	{"/media-servers", "media_servers"},
	{"/alerts", "alerts"},
	{"/subtitle-sites", "sites"},
	{"/own-traits", "own_traits"},
	{"/never-add", "never_add"},
	{"/pick-rules", "pick_rules"},
}

func wipe(t *testing.T) {
	t.Helper()
	for _, c := range wipeable {
		for _, it := range listItems(t, c.path, c.listKey) {
			if string(it["preset"]) == "true" {
				continue
			}
			code, raw := call(t, "DELETE", c.path+"/"+jsonx.Scalar(it["id"]), "")
			if code >= 300 {
				t.Fatalf("wipe %s/%s: %d %s", c.path, jsonx.Scalar(it["id"]), code, raw)
			}
		}
	}
}

func aboutOK(key string) bool {
	req, err := http.NewRequestWithContext(context.Background(), "GET", baseURL+"/api/v1/app/about", nil)
	if err != nil {
		return false
	}
	req.Header.Set("X-Api-Key", key)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

func fakeIndexerLog(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("docker", "logs", project+"-fakeindexer-1").CombinedOutput()
	if err != nil {
		t.Skipf("cannot read fake indexer log: %v", err)
	}
	return string(out)
}
