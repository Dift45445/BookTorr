package extractor

import (
	"os"
	"testing"
	"time"

	"booktorr/internal/testutil"
)

func TestMain(m *testing.M) {
	testutil.CleanupStaleTempDirs([]string{"booktorr-", "sparse-diag"}, time.Hour)
	testutil.CleanupStaleTempDirs([]string{"go-build"}, 24*time.Hour)
	os.Exit(m.Run())
}
