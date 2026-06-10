package daemon

import "strings"

type workflowRoute struct {
	runID string
	parts []string
	tail  string
}

func parseWorkflowRoute(path string) (workflowRoute, bool) {
	path = strings.TrimPrefix(path, "/v1/workflows/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return workflowRoute{}, false
	}
	route := workflowRoute{runID: parts[0], parts: parts}
	if len(parts) > 2 {
		route.tail = strings.Join(parts[2:], "/")
	}
	return route, true
}

func (route workflowRoute) matchesExact(name string) bool {
	return len(route.parts) == 2 && route.parts[1] == name
}

func (route workflowRoute) matchesNested(name string) bool {
	return len(route.parts) >= 3 && route.parts[1] == name
}
