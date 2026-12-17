package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kuskoman/logstash-exporter/internal/config"
	"github.com/kuskoman/logstash-exporter/test/e2e/harness"
)

func TestMigrateV1ToV2HTTPTimeout(t *testing.T) {
	t.Parallel()

	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("migration script requires Bash")
	}

	for _, tc := range []struct {
		name        string
		timeoutEnv  string
		wantTimeout time.Duration
	}{
		{"with_http_timeout", "HTTP_TIMEOUT=17s\n", 17 * time.Second},
		{"without_http_timeout", "", 2 * time.Second},
		{"with_empty_http_timeout", "HTTP_TIMEOUT=\n", 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			envFile := filepath.Join(dir, ".env")
			if err := os.WriteFile(envFile, []byte("LOGSTASH_URL=http://localhost:9600\n"+tc.timeoutEnv), 0600); err != nil {
				t.Fatalf("write v1 config: %v", err)
			}

			cmd := exec.CommandContext(t.Context(), bash, harness.RepoPath("scripts", "migrate_v1_to_v2.sh"), envFile)
			cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
			output, err := cmd.Output()
			if err != nil {
				t.Fatalf("migrate v1 config: %v", err)
			}

			configFile := filepath.Join(dir, "config.yml")
			if err := os.WriteFile(configFile, output, 0600); err != nil {
				t.Fatalf("write migrated config: %v", err)
			}
			migrated, err := config.GetConfig(configFile)
			if err != nil {
				t.Fatalf("load migrated config: %v", err)
			}
			if migrated.Logstash.HttpTimeout != tc.wantTimeout {
				t.Errorf("expected HTTP timeout %v, got %v", tc.wantTimeout, migrated.Logstash.HttpTimeout)
			}
		})
	}
}
