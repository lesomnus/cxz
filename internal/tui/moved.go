package tui

import tea "github.com/charmbracelet/bubbletea"

// Screens this TUI had before it became one conversation. Their keys and
// commands are answered with where the thing went, so a habit neither reaches
// the agent as a prompt nor silently does nothing. See docs/tui.md.
var movedKeys = map[string]string{
	"ctrl+q": "The session list moved: cxz session ls, then cxz chat SESSION",
	"ctrl+n": "Creating a session moved: cxz session new",
	"f2":     "Project titles moved: cxz project set --name",
	"f19":    "Settings moved: see cxz --help, or the web",
	// What a terminal sends for Ctrl+Shift+F.
	"f18":          "Searching every conversation moved: cxz conversation search",
	"ctrl+shift+f": "Searching every conversation moved: cxz conversation search",
}

var movedCommands = map[string]string{
	"/settings": "Settings moved: see cxz --help, or the web",
	"/memory":   "Memory moved: shared memory is on the web",
	"/logs":     "Session logs moved: cxz session logs SESSION",
}

func (m *model) movedKey(k tea.KeyMsg) bool {
	notice, ok := movedKeys[k.String()]
	if !ok || k.Paste {
		return false
	}
	m.notice = notice
	return true
}

func (m *model) movedCommand(name string) bool {
	notice, ok := movedCommands[name]
	if ok {
		m.notice = notice
	}
	return ok
}
