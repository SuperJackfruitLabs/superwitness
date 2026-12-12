//go:build integration

package testutil

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// TracesURLEnv and LogsURLEnv name a running VictoriaTraces and VictoriaLogs to use instead of
// starting containers: a CI job that runs them as services. Tests sharing one instance keep
// apart by writing and reading their own run ids, trace ids and service names.
const (
	TracesURLEnv = "TEST_VICTORIA_TRACES_URL"
	LogsURLEnv   = "TEST_VICTORIA_LOGS_URL"
)

// StartVictoria returns the base URL of a VictoriaTraces or VictoriaLogs (by image) that
// answers /health: the one its environment variable names, or a disposable container.
func StartVictoria(t *testing.T, image, port string) string {
	t.Helper()
	env := LogsURLEnv
	if strings.Contains(image, "victoria-traces") {
		env = TracesURLEnv
	}
	if u := strings.TrimRight(os.Getenv(env), "/"); u != "" {
		waitHealthy(t, u, 90*time.Second)
		return u
	}
	ctx := context.Background()
	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image: image, ExposedPorts: []string{port},
			WaitingFor: wait.ForHTTP("/health").WithPort(port).WithStartupTimeout(90 * time.Second),
		},
		Started: true,
	})
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start %s: %v", image, err)
	}
	ep, err := ctr.PortEndpoint(ctx, port, "http")
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

func waitHealthy(t *testing.T, base string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, base+"/health", nil) //nolint:gosec // G704: the URL is the test environment's own service address
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req) //nolint:gosec // G704: the URL is the test environment's own service address
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s/health not ready within %v (last error: %v)", base, within, err)
		}
		time.Sleep(time.Second)
	}
}
