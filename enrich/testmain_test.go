package enrich

import (
	"os"
	"testing"

	"github.com/blackdragon/blackdragon/db"
)

func TestMain(m *testing.M) {
	db.SuffixTestDatabase("enrich")
	os.Exit(m.Run())
}
