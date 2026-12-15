package payment

import "testing"

func TestSplitStateFinal(t *testing.T) {
	for estado, final := range map[SplitState]bool{
		SplitPending: false, SplitProcessing: false, SplitState("outro"): false,
		SplitCompleted: true, SplitPartial: true, SplitFailed: true,
	} {
		if estado.Final() != final {
			t.Errorf("%s: final = %v, queria %v", estado, !final, final)
		}
	}
}
