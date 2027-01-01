package queryplan

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/nyakang/nyadb/internal/db/contract"
)

type db2Plan struct {
	Version      int
	DatabaseType string
	Operators    []struct{ ID, Type, TotalCost string }
	Streams      []struct{ SourceType, SourceID, TargetType, TargetID, RowCount, ObjectSchema, ObjectName string }
	Predicates   []struct{ OperatorID, Text, HowApplied string }
}

func parseDB2(result contract.SQLResult) (*contract.ExecutionPlan, error) {
	invalid := errors.New("invalid or incomplete Db2 execution plan")
	sets := result.ResultSets()
	if result.Truncated || len(sets) != 1 || len(sets[0].Truncation) > 0 || len(sets[0].Rows) != 1 || len(sets[0].Rows[0]) != 1 {
		return nil, invalid
	}
	cell := sets[0].Rows[0][0]
	var p db2Plan
	if cell.Truncated || cell.Kind != contract.Text || len(cell.Text) > 8<<20 || json.Unmarshal([]byte(cell.Text), &p) != nil || p.Version != 1 || p.DatabaseType != "db2" || len(p.Operators) == 0 || len(p.Operators) > 10000 {
		return nil, invalid
	}
	nodes := map[string]*contract.PlanNode{}
	children := map[string][]string{}
	parent := map[string]bool{}
	details := map[string][]string{}
	metric := func(raw string) *float64 {
		v, e := strconv.ParseFloat(raw, 64)
		if e != nil || math.IsInf(v, 0) || math.IsNaN(v) || v < 0 {
			return nil
		}
		return &v
	}
	for _, op := range p.Operators {
		label := strings.TrimSpace(op.Type)
		if nodes[op.ID] != nil || op.ID == "" || label == "" {
			return nil, invalid
		}
		nodes[op.ID] = &contract.PlanNode{Label: label, Cost: metric(op.TotalCost)}
	}
	// Db2 streams point from a child operator or data object to its consumer.
	// Row counts are estimates on the outgoing stream, not on its target.
	for _, stream := range p.Streams {
		if stream.TargetType != "O" || nodes[stream.TargetID] == nil {
			return nil, invalid
		}
		id := stream.TargetID
		switch stream.SourceType {
		case "D":
			if stream.ObjectName != "" {
				details[id] = append(details[id], strings.TrimPrefix(stream.ObjectSchema+"."+stream.ObjectName, "."))
			}
		case "O":
			from := stream.SourceID
			if nodes[from] == nil || parent[from] {
				return nil, invalid
			}
			children[id] = append(children[id], from)
			parent[from] = true
			nodes[from].Rows = metric(stream.RowCount)
		default:
			return nil, invalid
		}
	}
	for _, pred := range p.Predicates {
		if nodes[pred.OperatorID] == nil {
			return nil, invalid
		}
		details[pred.OperatorID] = append(details[pred.OperatorID], strings.TrimSpace(pred.HowApplied+" "+pred.Text))
	}
	seen := map[string]bool{}
	var build func(string, int) (contract.PlanNode, error)
	build = func(id string, depth int) (contract.PlanNode, error) {
		if depth > 64 || seen[id] {
			return contract.PlanNode{}, invalid
		}
		seen[id] = true
		node := *nodes[id]
		node.Detail = strings.Join(details[id], "\n")
		for _, child := range children[id] {
			next, err := build(child, depth+1)
			if err != nil {
				return contract.PlanNode{}, err
			}
			node.Children = append(node.Children, next)
		}
		return node, nil
	}
	out := &contract.ExecutionPlan{Engine: "db2"}
	for _, op := range p.Operators {
		if !parent[op.ID] {
			root, err := build(op.ID, 0)
			if err != nil {
				return nil, err
			}
			out.Nodes = append(out.Nodes, root)
		}
	}
	if len(out.Nodes) != 1 || len(seen) != len(nodes) {
		return nil, invalid
	}
	return out, nil
}
