// Package ollama provides a clikit Act backend that talks to a local ollama
// daemon over HTTP. Importing it is the opt-in: the clikit core never pulls in
// a model runner on its own, and nothing here installs or launches a daemon —
// consumers bring their own ollama (and pull their own weights).
package ollama

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	clikit "github.com/atyrode/cli-kit"
)

// DefaultModel is the model a Commander uses unless overridden. A 3B instruct
// model is the sweet spot for facet classification: 0.5–1.5B models are too weak
// (they return uniform, undifferentiated picks), while 3B differentiates well
// and stays small enough for a resident daemon to hold cheaply. Warm latency on
// a short prompt is ~1–2s CPU-only, sub-second on a GPU; keep the classifier's
// output terse, since on CPU each generated token costs ~60ms. Configure per
// host via Commander.Model.
const DefaultModel = "qwen2.5:3b"

// DefaultEndpoint is the local ollama HTTP API. Loopback by design — nothing
// here reaches the network.
const DefaultEndpoint = "http://127.0.0.1:11434"

// Commander is a local-model Act backend: it POSTs to a resident ollama daemon
// and streams the model's output so the box shows it working, then Parse turns
// the completed output into a validated Action set. Unlike the omp backend it
// makes no subprocess and needs no auth — the model runs locally and stays warm,
// so there is no process-spawn or auth latency per call. It depends only on
// net/http.
//
// The classification prompt is neutral by design: it scopes a task to what the
// task objectively needs, never to any one operator's habits. Deliberate
// over-provisioning ("max everything for this one") stays a manual pick in the
// host tool, so the model's suggestion is always a sensible baseline.
type Commander struct {
	Endpoint string           // ollama base URL; defaults to DefaultEndpoint
	Model    string           // local model tag; defaults to DefaultModel
	System   clikit.DocCorpus // system prompt: the classifier's role/identity
	// KeepAlive controls how long ollama holds the model resident after this
	// call (e.g. "30m", or "-1" to never unload). Empty uses the daemon default.
	KeepAlive string
	// Wrap, if set, turns the raw user prompt into the message actually sent —
	// hosts use it to frame the task as classification and embed the prompt as
	// inert data (see the omp backend's Commander.Wrap).
	Wrap func(prompt string) string
	// Client, if set, is used for the HTTP call (tests inject a stub); otherwise
	// http.DefaultClient. The request carries the Propose context, so cancelling
	// it aborts the call.
	Client *http.Client
	// loaded is the shared user-controlled residency intent (see
	// clikit.Loadable): true after Load, false after Unload. It is a pointer so
	// copies of the value-type commander share one flag. When set, Propose pins
	// the model (keep_alive -1) while loaded and runs it transiently (keep_alive
	// 0 — evict after) while not, so the model only lingers in RAM when the user
	// has chosen to load it.
	loaded *bool
}

var (
	_ clikit.Commander = Commander{}
	_ clikit.Loadable  = Commander{}
)

// NewCommander builds a Commander with the default endpoint, local model, and
// the given system prompt (which must instruct the model to answer with a JSON
// object of settings). The model starts unloaded — the user loads it explicitly
// (see clikit.Loadable).
func NewCommander(system clikit.DocCorpus) Commander {
	unloaded := false
	return Commander{Endpoint: DefaultEndpoint, Model: DefaultModel, System: system, loaded: &unloaded}
}

// chatReq is the subset of ollama's /api/chat request we use.
type chatReq struct {
	Model    string    `json:"model"`
	Messages []message `json:"messages"`
	Stream   bool      `json:"stream"`
	// Format asks Ollama to constrain generation to valid JSON. Commanders
	// always return machine-parsed actions, so free-form output is never useful.
	Format string `json:"format"`
	// KeepAlive is any so it serialises correctly for both forms ollama accepts:
	// a duration string ("30m") OR a bare number (-1 = never unload). Sending -1
	// as the string "-1" fails ollama's duration parser ("missing unit"), so the
	// pin-forever case must go on the wire as a JSON number.
	KeepAlive any     `json:"keep_alive,omitempty"`
	Options   options `json:"options"`
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// options pins temperature to 0 so the same prompt yields the same settings — a
// classifier should be deterministic, not creative.
type options struct {
	Temperature float64 `json:"temperature"`
}

// chatChunk is one streamed NDJSON frame from /api/chat.
type chatChunk struct {
	Message message `json:"message"`
	Done    bool    `json:"done"`
	Error   string  `json:"error"`
}

// Propose POSTs the (wrapped) prompt to ollama and streams the model's output as
// it arrives. The channel closes when the model is done or the context is
// cancelled (which aborts the HTTP request).
func (o Commander) Propose(ctx context.Context, prompt string) (<-chan string, error) {
	endpoint := o.endpoint()
	model := o.model()
	msg := prompt
	if o.Wrap != nil {
		msg = o.Wrap(prompt)
	}
	msgs := make([]message, 0, 2)
	if o.System != "" {
		msgs = append(msgs, message{Role: "system", Content: string(o.System)})
	}
	msgs = append(msgs, message{Role: "user", Content: msg})

	body, err := json.Marshal(chatReq{
		Model:     model,
		Messages:  msgs,
		Stream:    true,
		Format:    "json",
		KeepAlive: o.proposeKeepAlive(),
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("reaching ollama at %s (is the daemon running?): %w", endpoint, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, fmt.Errorf("ollama returned %s", resp.Status)
	}
	return stream(ctx, resp.Body), nil
}

// Parse turns the model's completed output into proposed changes, reusing the
// same tolerant JSON extraction as the omp backend.
func (o Commander) Parse(output string) ([]clikit.Action, error) {
	return clikit.ParseActions(output)
}

// proposeKeepAlive is the keep_alive a Propose call carries: when the user has
// loaded the model, pin it (-1) so it stays; otherwise run it transiently (0 —
// evict right after) so a suggestion never silently leaves the model resident.
// With no residency flag (a hand-built commander) fall back to the KeepAlive
// field / daemon default.
func (o Commander) proposeKeepAlive() any {
	if o.loaded == nil {
		return keepAliveValue(o.KeepAlive)
	}
	if *o.loaded {
		return -1
	}
	return 0
}

// Load pins the model resident (keep_alive -1) so subsequent suggestions are
// warm; the first load pulls the weights into RAM and can take a while on CPU.
func (o Commander) Load(ctx context.Context) error {
	if o.loaded != nil {
		*o.loaded = true
	}
	return o.setResidency(ctx, -1)
}

// Unload evicts the model from memory (keep_alive 0), freeing its RAM.
func (o Commander) Unload(ctx context.Context) error {
	if o.loaded != nil {
		*o.loaded = false
	}
	return o.setResidency(ctx, 0)
}

// Loaded reports whether the model is resident right now, per the daemon's live
// process list (/api/ps) — the source of truth, independent of the intent flag.
func (o Commander) Loaded(ctx context.Context) (bool, error) {
	endpoint := o.endpoint()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/ps", nil)
	if err != nil {
		return false, err
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return false, fmt.Errorf("reaching ollama at %s (is the daemon running?): %w", endpoint, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("ollama returned %s", resp.Status)
	}
	var ps struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ps); err != nil {
		return false, err
	}
	model := o.model()
	for _, m := range ps.Models {
		if m.Name == model || m.Model == model {
			return true, nil
		}
	}
	return false, nil
}

// setResidency asks the daemon to hold (keepAlive -1) or drop (keepAlive 0) the
// model without generating: an empty-prompt /api/generate carrying only the
// keep_alive is ollama's idiom for load/unload.
func (o Commander) setResidency(ctx context.Context, keepAlive int) error {
	body, err := json.Marshal(map[string]any{"model": o.model(), "keep_alive": keepAlive})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint()+"/api/generate", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.client().Do(req)
	if err != nil {
		return fmt.Errorf("reaching ollama at %s (is the daemon running?): %w", o.endpoint(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama returned %s", resp.Status)
	}
	return nil
}

// endpoint, model, and client resolve the configured values with their defaults.
func (o Commander) endpoint() string {
	if o.Endpoint == "" {
		return DefaultEndpoint
	}
	return o.Endpoint
}

func (o Commander) model() string {
	if o.Model == "" {
		return DefaultModel
	}
	return o.Model
}

func (o Commander) client() *http.Client {
	if o.Client == nil {
		return http.DefaultClient
	}
	return o.Client
}

// keepAliveValue renders the configured keep-alive for the wire. Empty → omitted
// (daemon default governs). An integer string → a JSON number (ollama's only
// accepted form for -1 = never unload). Anything else → the string as-is (a Go
// duration like "30m").
func keepAliveValue(s string) any {
	if s == "" {
		return nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return s
}

// stream decodes the NDJSON stream, emitting each frame's content chunk on the
// returned channel and closing it when the stream ends or ctx is cancelled. It
// owns rc and closes it. An error frame is surfaced as text so the box can show
// what went wrong, mirroring the omp backend's stderr merge.
func stream(ctx context.Context, rc io.ReadCloser) <-chan string {
	ch := make(chan string)
	go func() {
		defer close(ch)
		defer rc.Close()
		sc := bufio.NewScanner(rc)
		sc.Buffer(make([]byte, 0, 8192), 1<<20)
		for sc.Scan() {
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			var chunk chatChunk
			if err := json.Unmarshal(line, &chunk); err != nil {
				continue // skip a malformed frame rather than abort the whole stream
			}
			out := chunk.Message.Content
			if chunk.Error != "" {
				out += chunk.Error
			}
			if out != "" {
				select {
				case ch <- out:
				case <-ctx.Done():
					return
				}
			}
			if chunk.Done {
				return
			}
		}
	}()
	return ch
}
