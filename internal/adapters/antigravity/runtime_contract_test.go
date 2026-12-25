package antigravity

import (
	"testing"

	"github.com/igorzygin/dsx/internal/app/apptest"
)

func TestRuntimeContract(t *testing.T) {
	rt := startTestRuntime(t, testFactory(t, ""), "contract", t.TempDir())
	apptest.RuntimeContract(t, rt)
}
