package analyse

import (
	"os"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
)

func TestMain(m *testing.M) {
	paths.DiskTime = 20 * time.Second // these tests are not about a slow disk
	os.Exit(m.Run())
}
