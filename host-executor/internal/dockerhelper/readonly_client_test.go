package dockerhelper

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeDockerSocket(t *testing.T, handler http.Handler) string {
	t.Helper()
	// Use the platform temp root. On macOS /tmp is commonly a symlink to
	// /private/tmp, which the production socket validator correctly rejects.
	root, err := os.MkdirTemp("", "dh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	path := filepath.Join(root, "docker.sock")
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil && strings.Contains(err.Error(), "operation not permitted") {
		t.Skipf("Unix sockets unavailable in this macOS sandbox: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = l.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	s := &http.Server{Handler: handler}
	go s.Serve(l)
	t.Cleanup(func() { _ = s.Close() })
	return path
}

func TestReadOnlyDockerClientVerifiesIdentityAndInspectsOnly(t *testing.T) {
	plan := fixturePlan()
	nonce := "operation-1"
	hash := mustPlanHash(plan)
	labels := map[string]string{"educraft360.managed": "true", "educraft360.school_slug": plan.SchoolSlug, "educraft360.project": plan.ProjectName, "educraft360.plan_hash": hash, "educraft360.operation_nonce": nonce}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "mutation", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_ping":
			_, _ = w.Write([]byte("OK"))
		case "/version":
			_ = json.NewEncoder(w).Encode(map[string]string{"Version": "25.0", "ApiVersion": "1.45"})
		case "/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"ID": "daemon-test", "SecurityOptions": []string{"rootless"}})
		case "/containers/educraft-school-alpha-school-app/json":
			_ = json.NewEncoder(w).Encode(DockerContainerInspection{ID: "app-id", Name: plan.App.Name, Image: plan.AppImage, ImageDigest: plan.AppImage, Labels: labels, Networks: map[string]DockerNetworkAttachment{plan.Network.PrivateNetwork: {}}})
		case "/containers/educraft-school-alpha-school-web/json":
			_ = json.NewEncoder(w).Encode(DockerContainerInspection{ID: "web-id", Name: plan.Web.Name, Image: plan.WebImage, ImageDigest: plan.WebImage, Labels: labels, Networks: map[string]DockerNetworkAttachment{plan.Network.PrivateNetwork: {Aliases: []string{plan.Network.WebAlias}}}})
		case "/networks/educraft-school-alpha-school_private":
			_ = json.NewEncoder(w).Encode(DockerNetworkInspection{ID: "network-id", Name: plan.Network.PrivateNetwork, Internal: true, Labels: labels})
		case "/volumes/educraft-school-alpha-school_storage":
			_ = json.NewEncoder(w).Encode(DockerVolumeInspection{ID: "storage-id", Name: plan.Volumes[0].Name, Persistent: true, Labels: labels})
		case "/volumes/educraft-school-alpha-school_bootstrap":
			_ = json.NewEncoder(w).Encode(DockerVolumeInspection{ID: "bootstrap-id", Name: plan.Volumes[1].Name, Persistent: false, Labels: labels})
		default:
			http.NotFound(w, r)
		}
	})
	socket := fakeDockerSocket(t, h)
	policy := fixturePolicy()
	client, err := NewReadOnlyDockerClient(ReadOnlyDockerConfig{SocketPath: socket, ExpectedDaemonID: "daemon-test", RequestTimeout: time.Second, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	identityProbe, err := VerifyReadOnlyDaemonIdentity(context.Background(), ReadOnlyDockerConfig{SocketPath: socket, ExpectedDaemonID: "daemon-test", RequestTimeout: time.Second})
	if err != nil || identityProbe.ID != "daemon-test" || !identityProbe.Rootless {
		t.Fatalf("identity-only probe: %+v %v", identityProbe, err)
	}
	identity, err := client.VerifyDaemon(context.Background())
	if err != nil || identity.ID != "daemon-test" || !identity.Rootless {
		t.Fatalf("identity: %+v %v", identity, err)
	}
	inspection, err := client.InspectDeployment(context.Background(), plan, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.App.ID != "app-id" || inspection.Web.ID != "web-id" || len(inspection.Volumes) != 2 {
		t.Fatalf("inspection: %+v", inspection)
	}
}

func TestReadOnlyDockerClientRejectsIdentitySocketAndResponseFailures(t *testing.T) {
	root := t.TempDir()
	if _, err := NewReadOnlyDockerClient(ReadOnlyDockerConfig{SocketPath: filepath.Join(root, "missing.sock"), ExpectedDaemonID: "daemon"}); err == nil {
		t.Fatal("missing socket accepted")
	}
	if _, err := NewReadOnlyDockerClient(ReadOnlyDockerConfig{SocketPath: "/var/run/docker.sock", ExpectedDaemonID: "daemon"}); err == nil {
		t.Fatal("production socket accepted")
	}
	wrong := fakeDockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			_, _ = w.Write([]byte("OK"))
			return
		}
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"Version":"25"}`))
			return
		}
		if r.URL.Path == "/info" {
			_, _ = w.Write([]byte(`{"ID":"wrong"}`))
			return
		}
		http.NotFound(w, r)
	}))
	policy := fixturePolicy()
	client, err := NewReadOnlyDockerClient(ReadOnlyDockerConfig{SocketPath: wrong, ExpectedDaemonID: "expected", RequestTimeout: time.Second, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.VerifyDaemon(context.Background()); err == nil {
		t.Fatal("wrong daemon identity accepted")
	}
	large := fakeDockerSocket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			_, _ = w.Write([]byte("OK"))
			return
		}
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(strings.Repeat("x", 128)))
			return
		}
		if r.URL.Path == "/info" {
			_, _ = w.Write([]byte(`{"ID":"daemon"}`))
			return
		}
	}))
	client, err = NewReadOnlyDockerClient(ReadOnlyDockerConfig{SocketPath: large, ExpectedDaemonID: "daemon", RequestTimeout: time.Second, MaxResponseBytes: 32, Policy: policy})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.VerifyDaemon(context.Background()); err == nil {
		t.Fatal("oversized daemon response accepted")
	}
}

func TestReadOnlyDockerClientRejectsOwnershipAndRoutingMismatch(t *testing.T) {
	plan := fixturePlan()
	labels := map[string]string{"educraft360.managed": "true", "educraft360.school_slug": plan.SchoolSlug, "educraft360.project": plan.ProjectName, "educraft360.plan_hash": mustPlanHash(plan), "educraft360.operation_nonce": "nonce"}
	bad := DockerContainerInspection{ID: "id", Name: plan.Web.Name, Image: plan.WebImage, ImageDigest: plan.WebImage, Labels: labels, Networks: map[string]DockerNetworkAttachment{plan.Network.PrivateNetwork: {}, plan.Network.RoutingNetwork: {}}}
	if err := ValidateContainerInspection(plan, bad, "web", "nonce"); err == nil {
		t.Fatal("routing network accepted")
	}
	labels["educraft360.plan_hash"] = "other"
	bad.Networks = map[string]DockerNetworkAttachment{plan.Network.PrivateNetwork: {}}
	if err := ValidateContainerInspection(plan, bad, "web", "nonce"); err == nil {
		t.Fatal("ownership mismatch accepted")
	}
	if os.Getuid() == 0 {
		t.Skip("root test environment is not supported")
	}
}
