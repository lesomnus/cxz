package tui

import (
	"context"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/lesomnus/bed"
	"github.com/lesomnus/cxz/api"
)

type projectClient struct{ api.SessionsClient }

func projectModel() *model {
	p := &api.Project{Id: "p", Name: "Project", Workspace: "/work", State: "running"}
	return &model{ctx: context.Background(), client: &projectClient{}, project: p, input: bed.New(), view: viewport.New(80, 15), width: 100, height: 25, events: map[string][]*api.Event{}, cursor: map[string]uint64{}}
}

func wideModel() *model {
	m := conversationModel()
	m.Update(tea.WindowSizeMsg{Width: 200, Height: 30})
	return m
}
