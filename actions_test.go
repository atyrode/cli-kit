package clikit

import "testing"

func TestParseActions(t *testing.T) {
	// Clean JSON, sorted deterministically, booleans normalised to on/off.
	got, err := ParseActions(`{"model":"fast","spark":true,"fable":false}`)
	if err != nil {
		t.Fatalf("ParseActions: %v", err)
	}
	want := []Action{{"fable", "off"}, {"model", "fast"}, {"spark", "on"}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("action %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestParseActionsEmbeddedInProse(t *testing.T) {
	out := "Sure! Here's my suggestion:\n{\"thinking\": \"high\"}\nHope that helps."
	got, err := ParseActions(out)
	if err != nil {
		t.Fatalf("ParseActions: %v", err)
	}
	if len(got) != 1 || got[0] != (Action{"thinking", "high"}) {
		t.Errorf("got %v, want [{thinking high}]", got)
	}
}

func TestParseActionsNoJSON(t *testing.T) {
	if _, err := ParseActions("I cannot help with that."); err == nil {
		t.Error("expected an error when there is no JSON object")
	}
}
