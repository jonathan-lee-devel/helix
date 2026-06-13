// Package dag builds a dependency graph from helix pipelines and provides the
// topological queries the scheduler needs: execution levels, per-node needs,
// transitive dependents, and cycle detection.
package dag

import (
	"fmt"
	"sort"
	"strings"

	"helix/internal/config"
)

// Graph is an immutable dependency graph over pipeline ids.
type Graph struct {
	order      []string                   // pipeline ids in input order
	nodes      map[string]config.Pipeline // id -> pipeline
	needs      map[string][]string        // id -> ids it depends on
	dependents map[string][]string        // id -> ids that depend on it
}

// Build constructs a Graph and verifies it is acyclic. It assumes ids are
// unique and needs are resolvable (see config.Validate); a missing need is
// reported defensively rather than panicking.
func Build(pipelines []config.Pipeline) (*Graph, error) {
	g := &Graph{
		nodes:      make(map[string]config.Pipeline, len(pipelines)),
		needs:      make(map[string][]string, len(pipelines)),
		dependents: make(map[string][]string, len(pipelines)),
	}
	for _, p := range pipelines {
		if _, dup := g.nodes[p.ID]; dup {
			return nil, fmt.Errorf("duplicate pipeline id %q", p.ID)
		}
		g.order = append(g.order, p.ID)
		g.nodes[p.ID] = p
		g.needs[p.ID] = append([]string(nil), p.Needs...)
	}
	for _, p := range pipelines {
		for _, n := range p.Needs {
			if _, ok := g.nodes[n]; !ok {
				return nil, fmt.Errorf("pipeline %q needs unknown pipeline %q", p.ID, n)
			}
			g.dependents[n] = append(g.dependents[n], p.ID)
		}
	}
	if cyc := g.findCycle(); cyc != nil {
		return nil, fmt.Errorf("dependency cycle: %s", strings.Join(cyc, " -> "))
	}
	return g, nil
}

// IDs returns pipeline ids in input order.
func (g *Graph) IDs() []string { return g.order }

// Node returns the pipeline for an id.
func (g *Graph) Node(id string) config.Pipeline { return g.nodes[id] }

// Needs returns the ids that id directly depends on.
func (g *Graph) Needs(id string) []string { return g.needs[id] }

// Levels returns ids grouped into topological waves: every pipeline in level n
// depends only on pipelines in levels < n. Within a level, input order is
// preserved. Used by `helix plan` to show execution order.
func (g *Graph) Levels() [][]string {
	indeg := make(map[string]int, len(g.order))
	remaining := make(map[string]bool, len(g.order))
	for _, id := range g.order {
		indeg[id] = len(g.needs[id])
		remaining[id] = true
	}
	var levels [][]string
	placed := 0
	for placed < len(g.order) {
		var level []string
		for _, id := range g.order {
			if remaining[id] && indeg[id] == 0 {
				level = append(level, id)
			}
		}
		if len(level) == 0 {
			break // unreachable for an acyclic graph
		}
		for _, id := range level {
			remaining[id] = false
			for _, dep := range g.dependents[id] {
				indeg[dep]--
			}
			placed++
		}
		levels = append(levels, level)
	}
	return levels
}

// Dependents returns the transitive set of ids that depend (directly or
// indirectly) on id, sorted for determinism. Used for skip propagation.
func (g *Graph) Dependents(id string) []string {
	seen := map[string]bool{}
	var walk func(string)
	walk = func(cur string) {
		for _, dep := range g.dependents[cur] {
			if !seen[dep] {
				seen[dep] = true
				walk(dep)
			}
		}
	}
	walk(id)
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// findCycle returns a cycle as a path of ids, or nil if the graph is acyclic.
func (g *Graph) findCycle() []string {
	const (
		white = 0 // unvisited
		gray  = 1 // on the current DFS stack
		black = 2 // fully explored
	)
	color := make(map[string]int, len(g.order))
	var stack []string

	var dfs func(string) []string
	dfs = func(id string) []string {
		color[id] = gray
		stack = append(stack, id)
		for _, dep := range g.dependents[id] {
			switch color[dep] {
			case gray:
				// Found a back-edge; slice the stack from dep to close the loop.
				for i, s := range stack {
					if s == dep {
						return append(append([]string(nil), stack[i:]...), dep)
					}
				}
			case white:
				if c := dfs(dep); c != nil {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		color[id] = black
		return nil
	}

	for _, id := range g.order {
		if color[id] == white {
			if c := dfs(id); c != nil {
				return c
			}
		}
	}
	return nil
}
