package views

// Helpers shared by templates (regular Go file, not a .templ).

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
