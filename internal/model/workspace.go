package model

type WorkspacePosition struct {
	Anchor        int     `json:"anchor"`
	Head          int     `json:"head"`
	SourceScroll  float64 `json:"source_scroll"`
	PreviewScroll float64 `json:"preview_scroll"`
	Mode          string  `json:"mode"`
}
type WorkspaceTab struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Path     string             `json:"path,omitempty"`
	Pinned   bool               `json:"pinned"`
	Position *WorkspacePosition `json:"position,omitempty"`
}
type WorkspaceSearch struct {
	Query  string  `json:"query"`
	Page   int     `json:"page"`
	Scroll float64 `json:"scroll"`
}
type Workspace struct {
	Version               int             `json:"version"`
	Tabs                  []WorkspaceTab  `json:"tabs"`
	ActiveTabID           string          `json:"active_tab_id"`
	LastOrdinaryNoteTabID string          `json:"last_ordinary_note_tab_id"`
	Search                WorkspaceSearch `json:"search"`
}
type WorkspaceResponse struct {
	BaseToken string    `json:"base_token"`
	Workspace Workspace `json:"workspace"`
}
type WorkspacePreferences struct {
	WarningEnabled   bool `json:"warning_enabled"`
	WarningThreshold int  `json:"warning_threshold"`
}

func EmptyWorkspace() Workspace { return Workspace{Version: 1, Tabs: []WorkspaceTab{}} }
func DefaultWorkspacePreferences() WorkspacePreferences {
	return WorkspacePreferences{WarningEnabled: true, WarningThreshold: 20}
}
