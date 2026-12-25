package opencode

import (
	"testing"

	"github.com/igorzygin/dsx/internal/app/apptest"
)

func TestRuntimeContract(t *testing.T) {
	apptest.RuntimeContract(t, start(t, factory(t, ""), "contract", t.TempDir()))
}
