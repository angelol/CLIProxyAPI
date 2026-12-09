//go:build darwin && cgo

package refreshguard

import "testing"

func TestNativePowerStateAndBoundedAssertion(t *testing.T) {
	state, err := readPowerState()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("native full wake=%v network ready=%v", state.awake, state.networkReady)
	release, err := holdIdleSleep()
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
}
