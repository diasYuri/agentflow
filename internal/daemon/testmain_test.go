package daemon

import (
	"os"
	"testing"

	"log/slog"
)

func TestMain(m *testing.M) {
	slog.SetDefault(newDiscardLogger())
	os.Exit(m.Run())
}
