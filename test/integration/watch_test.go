package integration

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"holyarrs-declarative/internal/jsonx"
)

type watcher struct {
	cmd    *exec.Cmd
	stderr *bytes.Buffer
	addr   string
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func startWatch(t *testing.T, e env, yamlBody string) (*watcher, string) {
	t.Helper()
	addr := freeAddr(t)
	cfg := writeConfig(t, "watch:\n  interval: 3s\n  poll: 200ms\n  healthAddr: \""+addr+"\"\n"+yamlBody)
	cmd := exec.Command(binary, "watch", "-config", cfg)
	cmd.Dir = repoRoot
	cmd.Env = os.Environ()
	for k, v := range e {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w := &watcher{cmd: cmd, stderr: &errb, addr: addr}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			_ = cmd.Wait()
		}
	})
	return w, cfg
}

func (w *watcher) status(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + w.addr + "/status")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var out map[string]json.RawMessage
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (w *watcher) waitReady(t *testing.T) {
	t.Helper()
	waitFor(t, "the first successful reconcile", 90*time.Second, func() bool {
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + w.addr + "/readyz")
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == 200
	})
}

func TestWatchModeReconcilesAndCorrectsDrift(t *testing.T) {
	wipe(t)
	resetNaming(t)
	t.Cleanup(func() {
		wipe(t)
		resetNaming(t)
	})
	body := "sources:\n  - name: watched\n    format: site\n    site: yts\n    protocol: torrent\n    priority: 11\n"
	w, cfg := startWatch(t, nil, body)
	w.waitReady(t)
	src := findByName(t, "/sources", "sources", "watched")
	if src == nil || jsonx.Scalar(src["priority"]) != "11" {
		t.Fatalf("the first reconcile did not create the source: %v", src)
	}
	resp, err := http.Get("http://" + w.addr + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v", err)
	}
	resp.Body.Close()

	call(t, "PUT", "/sources/"+jsonx.Scalar(src["id"]), `{"name":"watched","priority":2}`)
	waitFor(t, "drift to be corrected", 20*time.Second, func() bool {
		cur := findByName(t, "/sources", "sources", "watched")
		return cur != nil && jsonx.Scalar(cur["priority"]) == "11"
	})

	updated := "sources:\n  - name: watched\n    format: site\n    site: yts\n    protocol: torrent\n    priority: 12\n"
	header := "holyarrs:\n  url: " + baseURL + "\n  apiKeyFile: " + repoRoot + "/test/secrets/holyarrs_api_key\nwatch:\n  interval: 3s\n  poll: 200ms\n  healthAddr: \"" + w.addr + "\"\n"
	if err := os.WriteFile(cfg, []byte(header+updated), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a config edit to be applied", 20*time.Second, func() bool {
		cur := findByName(t, "/sources", "sources", "watched")
		return cur != nil && jsonx.Scalar(cur["priority"]) == "12"
	})

	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- w.cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SIGTERM should exit cleanly: %v\n%s", err, w.stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not stop on SIGTERM")
	}
}

func TestWatchModePicksUpRotatedSecrets(t *testing.T) {
	wipe(t)
	t.Cleanup(func() { wipe(t) })
	secretFile := writeSecret(t, "watch-key-one")
	body := "sources:\n  - name: wk\n    format: torznab\n    protocol: torrent\n    url: http://fakeindexer:9117/api\n    api_key: ${file:" + secretFile + "}\n    allow_local_network: true\n"
	w, _ := startWatch(t, nil, body)
	w.waitReady(t)
	id := jsonx.Scalar(findByName(t, "/sources", "sources", "wk")["id"])
	call(t, "POST", "/sources/"+id+"/test", "")
	if !strings.Contains(fakeIndexerLog(t), "apikey=watch-key-one") {
		t.Fatal("the first key never reached the indexer")
	}
	if err := os.WriteFile(secretFile, []byte("watch-key-two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the rotated key to reach the indexer", 20*time.Second, func() bool {
		call(t, "POST", "/sources/"+id+"/test", "")
		return strings.Contains(fakeIndexerLog(t), "apikey=watch-key-two")
	})
	if strings.Contains(w.stderr.String(), "watch-key-") {
		t.Fatalf("the log leaked a secret:\n%s", w.stderr.String())
	}
}

func TestWatchModeSurvivesAHolyArrsRestart(t *testing.T) {
	wipe(t)
	t.Cleanup(func() { wipe(t) })
	body := "sources:\n  - name: survivor\n    format: site\n    site: yts\n    protocol: torrent\n    priority: 14\n"
	w, _ := startWatch(t, nil, body)
	w.waitReady(t)
	if out, err := exec.Command("docker", "restart", project+"-holyarrs-1").CombinedOutput(); err != nil {
		t.Skipf("cannot restart the container: %v %s", err, out)
	}
	waitFor(t, "HolyArrs to come back", 90*time.Second, func() bool {
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(baseURL + "/healthz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})
	waitFor(t, "the API to accept the key again", 60*time.Second, func() bool {
		return aboutOK(apiKey)
	})
	src := findByName(t, "/sources", "sources", "survivor")
	call(t, "PUT", "/sources/"+jsonx.Scalar(src["id"]), `{"name":"survivor","priority":3}`)
	waitFor(t, "drift to be corrected after the restart", 60*time.Second, func() bool {
		cur := findByName(t, "/sources", "sources", "survivor")
		return cur != nil && jsonx.Scalar(cur["priority"]) == "14"
	})
	waitFor(t, "readiness after the restart", 30*time.Second, func() bool {
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + w.addr + "/readyz")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})
}

func newAPIKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return "hak_" + base64.RawURLEncoding.EncodeToString(b)
}

func TestWatchModeFollowsARotatedAPIKey(t *testing.T) {
	keyPath := repoRoot + "/test/secrets/holyarrs_api_key"
	original, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.WriteFile(keyPath, original, 0o644)
		_ = exec.Command("docker", "restart", project+"-holyarrs-1").Run()
		waitFor(t, "HolyArrs with the original key", 90*time.Second, func() bool {
			return aboutOK(strings.TrimSpace(string(original)))
		})
	})
	wipe(t)
	body := "sources:\n  - name: keyed\n    format: site\n    site: yts\n    protocol: torrent\n    priority: 15\n"
	w, _ := startWatch(t, nil, body)
	w.waitReady(t)

	rotatedKey := newAPIKey(t)
	rotated := rotatedKey + "\n"
	if err := os.WriteFile(keyPath, []byte(rotated), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", "restart", project+"-holyarrs-1").CombinedOutput(); err != nil {
		t.Skipf("cannot restart the container: %v %s", err, out)
	}
	waitFor(t, "HolyArrs to accept the rotated key", 90*time.Second, func() bool {
		req, err := http.NewRequest("GET", baseURL+"/api/v1/app/about", nil)
		if err != nil {
			return false
		}
		req.Header.Set("X-Api-Key", rotatedKey)
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})
	apiKey = rotatedKey
	src := findByName(t, "/sources", "sources", "keyed")
	call(t, "PUT", "/sources/"+jsonx.Scalar(src["id"]), `{"name":"keyed","priority":4}`)
	waitFor(t, "the watcher to correct drift with the new key", 60*time.Second, func() bool {
		cur := findByName(t, "/sources", "sources", "keyed")
		return cur != nil && jsonx.Scalar(cur["priority"]) == "15"
	})
	apiKey = strings.TrimSpace(string(original))
}

func TestWatchModeStaysUnreadyAndRetriesWhenTheConfigIsInvalid(t *testing.T) {
	wipe(t)
	addr := freeAddr(t)
	cfg := writeConfig(t, "watch:\n  interval: 3s\n  poll: 200ms\n  healthAddr: \""+addr+"\"\nsources:\n  - name: broken\n    api_key: ${env:DEFINITELY_NOT_SET_ANYWHERE}\n")
	cmd := exec.Command(binary, "watch", "-config", cfg)
	cmd.Dir = repoRoot
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
	}()
	w := &watcher{cmd: cmd, stderr: &errb, addr: addr}
	waitFor(t, "the health endpoint", 10*time.Second, func() bool {
		return w.status(t) != nil
	})
	time.Sleep(time.Second)
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + addr + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Fatalf("an unusable config must not be ready, got %d", resp.StatusCode)
	}
	if !strings.Contains(errb.String(), "DEFINITELY_NOT_SET_ANYWHERE") {
		t.Fatalf("the log should name the missing variable:\n%s", errb.String())
	}
	if got := listItems(t, "/sources", "sources"); len(got) != 0 {
		t.Fatalf("nothing may be written: %d", len(got))
	}
}
