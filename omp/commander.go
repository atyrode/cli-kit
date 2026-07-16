package omp

import (
	"context"
	"os/exec"

	clikit "github.com/atyrode/cli-kit"
)

// Commander is the omp-backed Act backend: it runs a headless omp turn whose
// system prompt (Docs) REPLACES omp's default agent prompt and instructs the
// model to reply with a JSON object of the changes to make. Propose streams that
// output so the box shows the model working; Parse turns it into a sorted,
// deterministic Action set. Thinking defaults off — this is a fast
// classification, not deep reasoning. Depends only on os/exec and cancels via
// the context.
type Commander struct {
	Bin      string           // omp binary; defaults to "omp"
	Model    string           // evaluator model; defaults to DefaultEvaluatorModel
	Thinking string           // reasoning level; defaults to "off" for speed
	Docs     clikit.DocCorpus // system prompt: the classifier's role/identity
	// Wrap, if set, turns the raw user prompt into the message actually sent to
	// omp. Hosts use it to frame the task as classification and embed the prompt
	// as inert data — since omp is an agent, a bare prompt is treated as a task to
	// perform, but a "produce this config for the following data" message is not.
	Wrap func(prompt string) string
}

var _ clikit.Commander = Commander{}

// NewCommander builds a Commander with the default binary, evaluator, and
// thinking off. Docs must instruct the model to answer with a JSON object.
func NewCommander(docs clikit.DocCorpus) Commander {
	return Commander{Bin: "omp", Model: DefaultEvaluatorModel, Thinking: "off", Docs: docs}
}

// execCommandContext is indirected so tests can substitute a stand-in for omp.
var execCommandContext = exec.CommandContext

// Propose runs omp and streams its output for live display.
func (o Commander) Propose(ctx context.Context, prompt string) (<-chan string, error) {
	bin := o.Bin
	if bin == "" {
		bin = "omp"
	}
	model := o.Model
	if model == "" {
		model = DefaultEvaluatorModel
	}
	msg := prompt
	if o.Wrap != nil {
		msg = o.Wrap(prompt)
	}
	cmd := execCommandContext(ctx, bin, ompArgs(model, o.Thinking, true, o.Docs, msg)...)
	return streamCmd(ctx, cmd)
}

// Parse turns the model's completed output into proposed changes.
func (o Commander) Parse(output string) ([]clikit.Action, error) {
	return clikit.ParseActions(output)
}
