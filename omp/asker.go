// Package omp provides clikit backends that shell out to the oh-my-pi CLI
// (https://github.com/can1357/oh-my-pi). Importing it is the opt-in: the clikit
// core never pulls in a model runner or a subprocess dependency on its own. The
// omp binary is invoked at runtime, never linked — consumers need `omp` on PATH
// (or set Bin explicitly).
package omp

import (
	"context"
	"os"
	"os/exec"

	clikit "github.com/atyrode/cli-kit"
)

// DefaultEvaluatorModel is the model an Asker uses unless overridden. Haiku is
// the cheapest input tier (input dominates, since the docs corpus is injected on
// every call) with strong structured-output instruction-following. Configure per
// host via Asker.Model.
const DefaultEvaluatorModel = "claude-haiku-4-5"

// Asker is the omp-backed Ask backend: it shells out to a headless omp run and
// streams the answer. It depends on nothing but os/exec. Cancelling the Ask
// context kills the omp subprocess (exec.CommandContext), satisfying
// esc-to-cancel.
type Asker struct {
	Bin           string           // omp binary; defaults to "omp" on PATH
	Model         string           // evaluator model; defaults to DefaultEvaluatorModel
	Docs          clikit.DocCorpus // grounding injected into omp's system prompt
	ReplaceSystem bool             // use docs as the complete system prompt and strip agent scaffolding
}

var _ clikit.Asker = Asker{}

// NewAsker builds an Asker grounded in docs, with the default binary and
// evaluator model.
func NewAsker(docs clikit.DocCorpus) Asker {
	return Asker{Bin: "omp", Model: DefaultEvaluatorModel, Docs: docs}
}

// ompArgs assembles the headless invocation: process one prompt and exit (-p),
// plain streamed text, no session, no tools. thinking (if set) pins the reasoning
// level. When replaceSystem is true the docs replace omp's default system prompt
// and its managed agent scaffolding (rules, skills, extensions) is stripped. This
// supports narrow grounded assistants and bare classifiers that must not inherit
// general coding-agent behavior. When false the docs are appended and the agent
// stays intact. Kept pure so the command line is unit-testable.
func ompArgs(model, thinking string, replaceSystem bool, docs clikit.DocCorpus, prompt string) []string {
	args := []string{"-p", "--mode", "text", "--no-session", "--no-tools"}
	if replaceSystem {
		args = append(args, "--no-rules", "--no-skills", "--no-extensions")
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if thinking != "" {
		args = append(args, "--thinking", thinking)
	}
	if docs != "" {
		flag := "--append-system-prompt"
		if replaceSystem {
			flag = "--system-prompt"
		}
		args = append(args, flag, string(docs))
	}
	return append(args, prompt)
}

// Ask starts omp and streams its stdout as it arrives. The returned channel
// closes when omp exits or the context is cancelled (which kills omp).
func (o Asker) Ask(ctx context.Context, prompt string) (<-chan string, error) {
	bin := o.Bin
	if bin == "" {
		bin = "omp"
	}
	model := o.Model
	if model == "" {
		model = DefaultEvaluatorModel
	}
	cmd := exec.CommandContext(ctx, bin, ompArgs(model, "", o.ReplaceSystem, o.Docs, prompt)...)
	return streamCmd(ctx, cmd)
}

// streamCmd starts cmd and streams its combined stdout+stderr in chunks. Merging
// stderr matters: omp reports failures (bad model, auth, rejected flags) there,
// so without it a failed run streams nothing and the box can't show what went
// wrong. It is separate from Ask so the streaming/cancellation machinery can be
// tested with any command.
func streamCmd(ctx context.Context, cmd *exec.Cmd) (<-chan string, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout = w
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		w.Close()
		r.Close()
		return nil, err
	}
	w.Close() // the child holds its own dup of the write end
	ch := make(chan string)
	go func() {
		defer close(ch)
		defer r.Close()
		defer func() { _ = cmd.Wait() }()
		buf := make([]byte, 512)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				select {
				case ch <- string(buf[:n]):
				case <-ctx.Done(): // process already being killed by the context
					return
				}
			}
			if rerr != nil {
				return
			}
		}
	}()
	return ch, nil
}
