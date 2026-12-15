package reportlearning

import (
	"os"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

// TestMain gives this package its own database (#80) before any test opens it,
// so reportlearning fixtures never contend with db/server/agent test tables.
func TestMain(m *testing.M) {
	db.SuffixTestDatabase("reportlearning")
	os.Exit(m.Run())
}
