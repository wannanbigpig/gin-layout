package workflow

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestCompileWorkflowGraph(t *testing.T) {
	nodes := []model.WorkflowNode{{Key: "b"}, {Key: "a"}}
	d := model.WorkflowDefinition{Nodes: nodes}
	require.NoError(t, compileGraph(&d))
	require.Equal(t, nodes, d.Nodes)
	_, ok := RejectTarget(d, 2)
	require.False(t, ok)

	path := []model.WorkflowEdge{
		{Source: "apply", Target: "a", Action: "approve"},
		{Source: "a", Target: "b", Action: "approve"},
		{Source: "b", Target: "end", Action: "approve"},
	}
	d.Graph = &model.WorkflowGraph{Edges: append(path, model.WorkflowEdge{Source: "b", Target: "a", Action: "reject"})}
	require.NoError(t, compileGraph(&d))
	require.Equal(t, "a", d.Nodes[0].Key)
	target, ok := RejectTarget(d, 2)
	require.True(t, ok)
	require.EqualValues(t, 1, target)
	_, ok = RejectTarget(d, 1)
	require.False(t, ok)
	d.Graph.Edges = append(path, model.WorkflowEdge{Source: "b", Target: "end", Action: "reject"})
	require.NoError(t, compileGraph(&d))
	_, ok = RejectTarget(d, 2)
	require.False(t, ok)
	for _, edges := range [][]model.WorkflowEdge{
		{{Source: "apply", Target: "a", Action: "approve", SourceAnchor: &model.WorkflowAnchor{Side: "center"}}, path[1], path[2]},
		{path[0], path[1], {Source: "b", Target: "end", Action: "approve", TargetAnchor: &model.WorkflowAnchor{Side: "left", Offset: 1.2}}},
		path[:2], append(path, path[1]),
		{path[0], path[1], {Source: "b", Target: "a", Action: "approve"}},
		{path[0], {Source: "a", Target: "end", Action: "approve"}},
		append(path, model.WorkflowEdge{Source: "b", Target: "missing", Action: "reject"}),
		append(path, model.WorkflowEdge{Source: "a", Target: "b", Action: "reject"}),
		append(path, model.WorkflowEdge{Source: "a", Target: "a", Action: "reject"}),
		append(path, model.WorkflowEdge{Source: "a", Target: "apply", Action: "unknown"}),
		append(d.Graph.Edges, model.WorkflowEdge{Source: "b", Target: "apply", Action: "reject"}),
	} {
		bad := model.WorkflowDefinition{Nodes: nodes, Graph: &model.WorkflowGraph{Edges: edges}}
		require.Error(t, compileGraph(&bad), "%v", edges)
	}
}
