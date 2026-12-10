package computer

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultEvidenceMaxChars  = 8000
	defaultEvidenceItemChars = 2000
	defaultEvidenceMaxItems  = 200
)

// Evidence observation kinds.
const (
	EvidenceRead   = "read"
	EvidenceOCR    = "ocr"
	EvidenceShot   = "screenshot"
	EvidenceAction = "action_effect"
	EvidenceUser   = "user_said"
)

// Observation is one piece of evidence: a deduplicated, redacted observation
// with its source, so a final answer can cite where a fact came from.
type Observation struct {
	Kind    string `json:"kind"`
	App     string `json:"app,omitempty"`
	Window  string `json:"window,omitempty"`
	Source  string `json:"source,omitempty"`
	Text    string `json:"text,omitempty"`
	MediaID string `json:"mediaId,omitempty"`
	At      int64  `json:"at,omitempty"`

	key string
}

// Ledger accumulates bounded, deduplicated, redacted observations.
type Ledger struct {
	mu           sync.Mutex
	maxChars     int
	maxItemChars int
	maxItems     int
	seen         map[string]bool
	items        []Observation
	sources      map[string]int
}

// NewLedger builds a ledger capped at maxChars of total text (0 uses a default).
func NewLedger(maxChars int) *Ledger {
	if maxChars <= 0 {
		maxChars = defaultEvidenceMaxChars
	}

	return &Ledger{
		maxChars:     maxChars,
		maxItemChars: defaultEvidenceItemChars,
		maxItems:     defaultEvidenceMaxItems,
		seen:         map[string]bool{},
		sources:      map[string]int{},
	}
}

// Record adds an observation. Repeated identical observations are dropped;
// secrets are redacted; the total text is bounded.
func (l *Ledger) Record(obs Observation) {
	if l == nil {
		return
	}

	obs.Text = truncateEvidence(redactEvidence(obs.Text), l.maxItemChars)
	key := obs.Kind + "|" + obs.App + "|" + obs.MediaID + "|" + hashEvidence(obs.Text)

	l.mu.Lock()
	defer l.mu.Unlock()

	if l.seen[key] {
		return
	}

	l.seen[key] = true
	obs.key = key
	obs.At = time.Now().Unix()
	l.items = append(l.items, obs)

	if obs.Source != "" {
		l.sources[obs.Source]++
	}

	l.trimLocked()
}

// Items returns a copy of the recorded observations.
func (l *Ledger) Items() []Observation {
	if l == nil {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]Observation(nil), l.items...)
}

// Sources returns a copy of the source counts.
func (l *Ledger) Sources() map[string]int {
	if l == nil {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	out := make(map[string]int, len(l.sources))
	for key, value := range l.sources {
		out[key] = value
	}

	return out
}

// Text renders the ledger as a bounded block of sourced observations.
func (l *Ledger) Text() string {
	if l == nil {
		return ""
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	var b strings.Builder

	for _, obs := range l.items {
		if obs.Text == "" {
			continue
		}

		b.WriteString("[")
		b.WriteString(obs.Source)
		b.WriteString("] ")
		b.WriteString(obs.Text)
		b.WriteString("\n")
	}

	return strings.TrimRight(b.String(), "\n")
}

func (l *Ledger) trimLocked() {
	for len(l.items) > 0 && (len(l.items) > l.maxItems || l.textLenLocked() > l.maxChars) {
		dropped := l.items[0]
		l.items = l.items[1:]

		delete(l.seen, dropped.key)

		if dropped.Source != "" {
			l.sources[dropped.Source]--
			if l.sources[dropped.Source] <= 0 {
				delete(l.sources, dropped.Source)
			}
		}
	}
}

func (l *Ledger) textLenLocked() int {
	total := 0
	for _, obs := range l.items {
		total += utf8.RuneCountInString(obs.Text) + utf8.RuneCountInString(obs.Source) + 4
	}

	return total
}

var evidenceSecretPattern = regexp.MustCompile(
	`(?i)(password|passwd|pwd|secret|token|api[_-]?key|密码|密钥|口令)\s*[:=：]\s*\S+`)

// redactEvidence masks common secret-looking key/value pairs.
func redactEvidence(text string) string {
	if text == "" {
		return text
	}

	return evidenceSecretPattern.ReplaceAllString(text, "$1: [redacted]")
}

func truncateEvidence(text string, max int) string {
	if max <= 0 {
		return text
	}

	runes := []rune(text)
	if len(runes) <= max {
		return text
	}

	return string(runes[:max]) + "…"
}

func hashEvidence(text string) string {
	sum := sha256.Sum256([]byte(text))

	return hex.EncodeToString(sum[:8])
}
