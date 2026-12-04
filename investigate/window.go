package investigate

import (
	"encoding/json"

	"github.com/serendip-infra/serendip-infra/core/ai"
)

// bytesPerToken is how many bytes of a tool result count as one token
// when estimating. Low on purpose: IDs, JSON and log lines tokenise
// worse than prose, and an estimate over the window costs the run.
const bytesPerToken = 2

// minResult is the smallest tool result worth sending; below it the
// window is treated as full.
const minResult = 512

// window keeps a run's conversation inside the endpoint's context window
// (the connection's contextTokens; spec 029 T018: a 16k-token window was
// overrun by a log read and the run failed). The last answer's usage is
// the conversation's size; tool results added since are estimated, and
// cut to fit, leaving room for the model's answer.
type window struct {
	limit int // the window, in tokens
	used  int // the conversation's size, in tokens, as best known
}

func newWindow(contextTokens int) *window { return &window{limit: contextTokens} }

// seen records an answer: its prompt and completion are the conversation
// so far. An endpoint that reports no usage is estimated from msgs and
// tools instead.
func (w *window) seen(u ai.Usage, msgs []ai.Message, tools []ai.Tool) {
	if t := u.PromptTokens + u.CompletionTokens; t > 0 {
		w.used = t
		return
	}
	b, _ := json.Marshal(msgs)
	t, _ := json.Marshal(tools)
	w.used = (len(b) + len(t)) / bytesPerToken
}

// add counts text added to the conversation since the last answer.
func (w *window) add(text string) { w.used += len(text)/bytesPerToken + 8 }

// reserve is the room kept for the model's answer (a report, or a chat
// answer): an eighth of the window, at least 1024 tokens.
func (w *window) reserve() int { return max(w.limit/8, 1024) }

// room is how many bytes the next of n tool results may take, at most
// MaxToolResult; 0 when the window is full.
func (w *window) room(n int) int {
	free := (w.limit - w.reserve() - w.used) * bytesPerToken
	if n > 1 {
		free /= n
	}
	if free < minResult {
		return 0
	}
	return min(free, MaxToolResult)
}
