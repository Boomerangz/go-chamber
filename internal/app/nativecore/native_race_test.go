package nativecore

import (
	"context"
	"sync"
	"testing"
)

// Run with -race: attaching one runtime writes the native id that another
// sender reads to resume.
func TestConcurrentSendsReadTheNativeIDSafely(t *testing.T) {
	for range 20 {
		m, _, _, factory, _ := newTestManager(t)
		snap := createClaude(t, m)
		factory.runtimes = []*fakeRuntime{newFakeRuntime("n1"), newFakeRuntime("n1")}
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() { _ = m.SendMessage(context.Background(), snap.ID, "hi") })
		}
		wg.Wait()
		m.Close()
	}
}
