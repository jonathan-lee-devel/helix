// Package inputs resolves a pipeline's trigger-time parameters, falling back to
// interactive prompts for any declared in `prompt:` that have no value in the
// YAML. Resolution is done up front (before the concurrent run starts) so the
// operator answers all prompts at once rather than at unpredictable moments.
package inputs

import (
	"bufio"
	"fmt"
	"io"
	"strings"

	"helix/internal/config"
)

// Prompter asks the operator for a parameter value. In non-interactive mode it
// refuses to prompt and returns an error instead.
type Prompter struct {
	In             io.Reader
	Out            io.Writer
	NonInteractive bool

	reader *bufio.Reader
}

// NewPrompter builds a Prompter over the given streams.
func NewPrompter(in io.Reader, out io.Writer, nonInteractive bool) *Prompter {
	return &Prompter{In: in, Out: out, NonInteractive: nonInteractive, reader: bufio.NewReader(in)}
}

// ask reads one line for a single parameter.
func (p *Prompter) ask(pipelineID, param string) (string, error) {
	if p.NonInteractive {
		return "", fmt.Errorf("pipeline %q needs input %q but --non-interactive is set", pipelineID, param)
	}
	fmt.Fprintf(p.Out, "%s: enter value for %q: ", pipelineID, param)
	line, err := p.reader.ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("reading input for %q/%q: %w", pipelineID, param, err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// Resolve merges declared params with prompted values for one pipeline. A YAML
// value always wins over a prompt.
func Resolve(pl config.Pipeline, pr *Prompter) (map[string]string, error) {
	out := make(map[string]string, len(pl.Params)+len(pl.Prompt))
	for k, v := range pl.Params {
		out[k] = v
	}
	for _, name := range pl.Prompt {
		if _, ok := out[name]; ok {
			continue // YAML value provided; no prompt needed
		}
		val, err := pr.ask(pl.ID, name)
		if err != nil {
			return nil, err
		}
		out[name] = val
	}
	return out, nil
}

// ResolveInto resolves params for every pipeline whose id is selected and writes
// the result back into the pipeline's Params, leaving non-selected pipelines
// untouched. Selection lets `resume` skip pipelines that will not be retriggered.
func ResolveInto(pipelines []config.Pipeline, selected func(id string) bool, pr *Prompter) error {
	for i := range pipelines {
		if selected != nil && !selected(pipelines[i].ID) {
			continue
		}
		params, err := Resolve(pipelines[i], pr)
		if err != nil {
			return err
		}
		pipelines[i].Params = params
	}
	return nil
}
