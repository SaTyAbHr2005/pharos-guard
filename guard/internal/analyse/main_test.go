package analyse

import (
	"os"
	"testing"
	"time"

	"github.com/SaTyAbHr2005/pharos-guard/guard/internal/paths"
)

func TestMain(m *testing.M) {
	paths.DiskTime = 20 * time.Second // these tests are not about a slow disk
	// The settings of git in the real home folder must not matter here.
	home, err := os.MkdirTemp("", "pharos-home")
	if err != nil {
		panic(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if err := os.Setenv(name, home); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	if err := os.RemoveAll(home); err != nil {
		panic(err)
	}
	os.Exit(code)
}
