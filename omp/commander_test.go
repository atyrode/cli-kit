package omp

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	clikit "github.com/atyrode/cli-kit"
)

func TestCommanderProposeParse(t *testing.T) {
	o := Commander{Bin: "x", Model: "m"}
	// Substitute a stand-in for omp that streams a fixed JSON object; Propose
	// builds its own args, which the helper ignores.
	orig := execCommandContext
	execCommandContext = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		c := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess")
		c.Env = append(os.Environ(), "GO_HELPER=json")
		return c
	}
	defer func() { execCommandContext = orig }()

	ch, err := o.Propose(context.Background(), "quick but precise")
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	var out strings.Builder
	for s := range ch {
		out.WriteString(s)
	}
	got, err := o.Parse(out.String())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(got) != 2 || got[0] != (clikit.Action{Key: "model", Value: "fast"}) || got[1] != (clikit.Action{Key: "thinking", Value: "high"}) {
		t.Errorf("proposal = %v, want [{model fast} {thinking high}]", got)
	}
}
