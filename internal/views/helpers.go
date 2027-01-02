package views

import "fmt"

// Helpers shared by templates (regular Go file, not a .templ).

// terminalPagePath builds the terminal page URL for a container.
func terminalPagePath(containerID string) string {
	return fmt.Sprintf("/containers/%s/terminal", containerID)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefModel(s *string) string { return deref(s) }

// chatActiveClass marks the active chat in the sidebar.
func chatActiveClass(active bool) string {
	if active {
		return "active"
	}
	return ""
}
