package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"helix/internal/config"
	"helix/internal/engine"
)

// progress renders a live, in-place table of every pipeline being tracked and
// its current state, with a running counter and elapsed-time clock. It is driven
// off engine transitions (via observe) plus a ticker that animates the spinner
// and advances the elapsed clocks while nothing transitions.
//
// On a TTY it redraws the table in place using ANSI cursor control. When stdout
// is not a terminal (CI, pipes, redirects) it degrades to one plain line per
// meaningful transition, leaving the canonical summary to close things out.
type progress struct {
	mu      sync.Mutex
	name    string
	order   []string                     // pipeline ids in config order
	results map[string]engine.NodeResult // current state per id
	idWidth int
	started time.Time

	out    io.Writer
	tty    bool
	colors bool

	prevLines int
	frame     int
	ticker    *time.Ticker
	done      chan struct{}
}

var spinnerFrames = []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")

// ANSI styling codes. Only emitted when colors is enabled.
const (
	colReset  = "\033[0m"
	colBold   = "\033[1m"
	colDim    = "\033[2m"
	colRed    = "\033[31m"
	colGreen  = "\033[32m"
	colYellow = "\033[33m"
	colBlue   = "\033[34m"
	colCyan   = "\033[36m"
)

const (
	maxIDWidth  = 28
	maxErrWidth = 20
)

// newProgress builds a renderer for cfg writing to out. out is typically
// os.Stdout; its file mode decides whether live in-place rendering is used.
func newProgress(cfg *config.Config, out *os.File) *progress {
	order := make([]string, 0, len(cfg.Pipelines))
	results := make(map[string]engine.NodeResult, len(cfg.Pipelines))
	width := len("PIPELINE")
	for _, p := range cfg.Pipelines {
		order = append(order, p.ID)
		results[p.ID] = engine.NodeResult{State: engine.StatePending}
		if len(p.ID) > width {
			width = len(p.ID)
		}
	}
	if width > maxIDWidth {
		width = maxIDWidth
	}
	tty := isTerminal(out)
	return &progress{
		name:    cfg.Name,
		order:   order,
		results: results,
		idWidth: width,
		started: time.Now(),
		out:     out,
		tty:     tty,
		colors:  tty && os.Getenv("NO_COLOR") == "",
		done:    make(chan struct{}),
	}
}

// observe is the engine.Observer: it records a transition and refreshes output.
func (p *progress) observe(id string, nr engine.NodeResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.results[id]; !ok {
		return
	}
	p.results[id] = nr
	if p.tty {
		p.render()
	} else {
		p.logLine(id, nr)
	}
}

// start begins the animation ticker (TTY only). It must be paired with stop.
func (p *progress) start() {
	if !p.tty {
		return
	}
	p.ticker = time.NewTicker(120 * time.Millisecond)
	go func() {
		for {
			select {
			case <-p.done:
				return
			case <-p.ticker.C:
				p.mu.Lock()
				p.frame++
				p.render()
				p.mu.Unlock()
			}
		}
	}()
}

// stop halts the ticker and clears the live region so the caller can print the
// final summary cleanly. Safe to call when start was a no-op.
func (p *progress) stop() {
	if !p.tty {
		return
	}
	p.ticker.Stop()
	close(p.done)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.prevLines > 0 {
		fmt.Fprintf(p.out, "\033[%dA\033[J", p.prevLines)
		p.prevLines = 0
	}
}

// render redraws the table in place. The caller must hold p.mu.
func (p *progress) render() {
	lines := p.lines()
	var b strings.Builder
	if p.prevLines > 0 {
		fmt.Fprintf(&b, "\033[%dA", p.prevLines) // cursor up to the block's top
	}
	b.WriteString("\033[J") // clear from cursor to end of screen
	for _, ln := range lines {
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	io.WriteString(p.out, b.String())
	p.prevLines = len(lines)
}

// lines builds the full live block: a header counter, a column header, and one
// row per pipeline. The caller must hold p.mu.
func (p *progress) lines() []string {
	spin := string(spinnerFrames[p.frame%len(spinnerFrames)])
	done, total := p.tally()
	head := spin
	if done == total {
		head = "✔"
	}
	header := fmt.Sprintf("  %s  %s  %s  %s",
		p.paint(head, colBlue),
		p.paint(fmt.Sprintf("run %q", truncate(p.name, 30)), colBold),
		p.paint(fmtDuration(time.Since(p.started)), colDim),
		p.summaryLine(),
	)
	colHeader := p.paint(
		fmt.Sprintf("  %-10s  %-*s  %8s", "STATUS", p.idWidth, "PIPELINE", "ELAPSED"),
		colDim,
	)
	lines := []string{"", header, "", colHeader}
	for _, id := range p.order {
		lines = append(lines, p.row(id, spin))
	}
	return lines
}

// row renders one pipeline's line: status glyph + label, id, elapsed, and a
// short error snippet for failures. Kept narrow by construction so it does not
// wrap on an 80-column terminal (which would corrupt the cursor math).
func (p *progress) row(id, spin string) string {
	nr := p.results[id]
	glyph, label, c := styleFor(nr.State)
	if nr.State == engine.StateBuilding {
		glyph = spin
	}
	status := p.paint(fmt.Sprintf("%s %-8s", glyph, label), c)
	idCol := fmt.Sprintf("%-*s", p.idWidth, truncate(id, p.idWidth))
	elapsed := p.paint(fmt.Sprintf("%8s", p.elapsed(nr)), colDim)

	line := fmt.Sprintf("  %s  %s  %s", status, idCol, elapsed)
	if nr.Err != nil {
		line += "  " + p.paint("("+truncate(nr.Err.Error(), maxErrWidth)+")", colDim)
	}
	return line
}

// summaryLine is the compact running counter shown in the header. It collapses
// the nine states into a few bounded buckets so the line never wraps.
func (p *progress) summaryLine() string {
	var done, running, waiting, failed, skipped int
	for _, id := range p.order {
		switch p.results[id].State {
		case engine.StateSucceeded:
			done++
		case engine.StateFailed, engine.StateAborted:
			done++
			failed++
		case engine.StateSkipped:
			done++
			skipped++
		case engine.StateReady, engine.StateQueued, engine.StateBuilding:
			running++
		default: // pending, blocked
			waiting++
		}
	}
	parts := []string{fmt.Sprintf("%d/%d done", done, len(p.order))}
	if running > 0 {
		parts = append(parts, fmt.Sprintf("%d running", running))
	}
	if waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting", waiting))
	}
	if failed > 0 {
		parts = append(parts, p.paint(fmt.Sprintf("%d failed", failed), colRed))
	}
	if skipped > 0 {
		parts = append(parts, p.paint(fmt.Sprintf("%d skipped", skipped), colYellow))
	}
	return strings.Join(parts, p.paint(" · ", colDim))
}

// logLine is the non-TTY fallback: a single line per meaningful transition.
func (p *progress) logLine(id string, nr engine.NodeResult) {
	switch nr.State {
	case engine.StateQueued, engine.StateBuilding, engine.StateSucceeded,
		engine.StateFailed, engine.StateAborted, engine.StateSkipped:
	default:
		return
	}
	done, total := p.tally()
	fmt.Fprintf(p.out, "[%d/%d] %-*s %s\n", done, total, p.idWidth, id, nr.State)
}

// tally counts how many pipelines have reached a terminal state.
func (p *progress) tally() (done, total int) {
	for _, id := range p.order {
		if p.results[id].State.Terminal() {
			done++
		}
	}
	return done, len(p.order)
}

// elapsed is the wall-clock time a node has spent since it started, live while
// in-flight and frozen once finished.
func (p *progress) elapsed(nr engine.NodeResult) string {
	if nr.Started.IsZero() {
		return "-"
	}
	end := nr.Ended
	if end.IsZero() {
		end = time.Now()
	}
	return fmtDuration(end.Sub(nr.Started))
}

// paint wraps s in ANSI codes when colors are enabled, otherwise returns s.
func (p *progress) paint(s string, codes ...string) string {
	if !p.colors || len(codes) == 0 {
		return s
	}
	return strings.Join(codes, "") + s + colReset
}

// styleFor maps a node state to its glyph, label, and color.
func styleFor(st engine.NodeState) (glyph, label, color string) {
	switch st {
	case engine.StatePending:
		return "·", "pending", colDim
	case engine.StateBlocked:
		return "⏸", "blocked", colDim
	case engine.StateReady:
		return "•", "ready", colCyan
	case engine.StateQueued:
		return "◷", "queued", colCyan
	case engine.StateBuilding:
		return "", "building", colBlue // glyph filled with the spinner frame
	case engine.StateSucceeded:
		return "✔", "done", colGreen
	case engine.StateFailed:
		return "✘", "failed", colRed
	case engine.StateAborted:
		return "⊘", "aborted", colYellow
	case engine.StateSkipped:
		return "–", "skipped", colDim
	}
	return "?", "unknown", ""
}

// fmtDuration renders d as m:ss, or h:mm:ss past an hour.
func fmtDuration(d time.Duration) string {
	d = d.Round(time.Second)
	h := int(d / time.Hour)
	m := int(d/time.Minute) % 60
	s := int(d/time.Second) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// truncate shortens s to at most n visible bytes, marking elision with an
// ellipsis. IDs and names are effectively ASCII, so byte width is fine here.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}

// isTerminal reports whether f is a character device (an interactive terminal).
func isTerminal(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// chainObservers composes observers into one, skipping nils. Returns nil if
// none remain.
func chainObservers(obs ...engine.Observer) engine.Observer {
	active := make([]engine.Observer, 0, len(obs))
	for _, o := range obs {
		if o != nil {
			active = append(active, o)
		}
	}
	switch len(active) {
	case 0:
		return nil
	case 1:
		return active[0]
	default:
		return func(id string, nr engine.NodeResult) {
			for _, o := range active {
				o(id, nr)
			}
		}
	}
}
