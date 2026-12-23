package workflow

import "github.com/wannanbigpig/gin-layout/internal/model"

// validAnchor 兼容未指定端点的旧连线，手动定位时限定在节点边框上。
func validAnchor(a *model.WorkflowAnchor) bool {
	return a == nil || (a.Offset >= 0 && a.Offset <= 1 &&
		(a.Side == "top" || a.Side == "right" || a.Side == "bottom" || a.Side == "left"))
}

// compileGraph 将通过连线编排为唯一主路径，草稿、预览和工单统一使用这个顺序。
func compileGraph(d *model.WorkflowDefinition) error {
	if d.Graph == nil {
		return nil
	}
	nodes := make(map[string]model.WorkflowNode, len(d.Nodes))
	for _, n := range d.Nodes {
		if !validKey(n.Key) || n.Key == "apply" || n.Key == "end" || nodes[n.Key].Key != "" {
			return invalid("审批节点标识无效或重复")
		}
		nodes[n.Key] = n
	}
	for key := range d.Graph.Positions {
		if key != "apply" && key != "end" && nodes[key].Key == "" {
			return invalid("画布包含未知节点的坐标")
		}
	}
	pass, reject := map[string]string{}, map[string]string{}
	for _, edge := range d.Graph.Edges {
		if !validAnchor(edge.SourceAnchor) || !validAnchor(edge.TargetAnchor) {
			return invalid("连线端点必须位于节点边框上")
		}
		src, dst := edge.Source, edge.Target
		switch edge.Action {
		case "approve":
			if (src != "apply" && nodes[src].Key == "") || (dst != "end" && nodes[dst].Key == "") || pass[src] != "" {
				return invalid("通过连线的起点或终点无效，或同一出口存在多条连线")
			}
			pass[src] = dst
		case "reject":
			if nodes[src].Key == "" || (dst != "apply" && dst != "end" && nodes[dst].Key == "") || reject[src] != "" {
				return invalid("拒绝连线的起点或终点无效，或同一出口存在多条连线")
			}
			reject[src] = dst
		default:
			return invalid("未知的流程连线类型")
		}
	}
	ordered := make([]model.WorkflowNode, 0, len(nodes))
	visited := map[string]bool{"apply": true}
	for key := pass["apply"]; key != "end"; key = pass[key] {
		if key == "" || visited[key] {
			return invalid("请从申请表单依次连接所有审批节点至结束，通过路径不能成环")
		}
		// 除直接办结外，拒绝只能回到已经经过的节点，不能借拒绝跳过审批。
		if dst := reject[key]; dst != "" && dst != "end" && !visited[dst] {
			return invalid("“" + nodes[key].Name + "”的拒绝目标只能是申请表单、之前的审批节点或结束")
		}
		visited[key] = true
		ordered = append(ordered, nodes[key])
	}
	if len(ordered) != len(nodes) || len(ordered) == 0 {
		return invalid("通过路径须包含所有审批节点，且至少有一个审批节点")
	}
	d.Nodes = ordered
	return nil
}

// RejectTarget 根据发布版本中的节点序号解析拒绝目标。0=申请表单，未连线或直连结束均返回 false（拒绝办结）。
func RejectTarget(d model.WorkflowDefinition, number uint) (uint, bool) {
	if d.Graph == nil || number == 0 || number > uint(len(d.Nodes)) {
		return 0, false
	}
	for _, edge := range d.Graph.Edges {
		if edge.Action != "reject" || edge.Source != d.Nodes[number-1].Key {
			continue
		}
		if edge.Target == "end" {
			return 0, false
		}
		if edge.Target == "apply" {
			return 0, true
		}
		for i, n := range d.Nodes {
			if n.Key == edge.Target {
				return uint(i + 1), true
			}
		}
	}
	return 0, false
}
