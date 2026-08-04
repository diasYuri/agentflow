package agentchannel

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/diasYuri/agentflow/internal/agentchannel/events"
	"github.com/diasYuri/agentflow/internal/agentchannel/persistence"
	"github.com/diasYuri/agentflow/internal/agentchannel/session"
)

// ResolveConversation returns an existing external conversation or creates a
// new session for it. Web callers may skip this and use explicit session IDs.
func (s *Service) ResolveConversation(ctx context.Context, input ConversationInput) (persistence.Session, error) {
	return s.Sessions.ResolveOrCreateByExternalKey(ctx, session.CreateInput{
		WorkspaceID:         input.WorkspaceID,
		ActorID:             input.ActorID,
		ActorKind:           input.ActorKind,
		ProjectName:         input.ProjectName,
		Title:               input.Title,
		Provider:            input.Provider,
		Model:               input.Model,
		Source:              input.Source,
		ExternalKey:         input.ExternalKey,
		ExternalWorkspaceID: input.ExternalWorkspaceID,
		ExternalChannelID:   input.ExternalChannelID,
		ExternalThreadID:    input.ExternalThreadID,
		ExternalUserID:      input.ExternalUserID,
		Metadata:            input.Metadata,
	})
}

// SubmitUserMessage persists a user message, publishes it, and optionally
// starts assistant processing. It is the preferred entrypoint for non-web
// adapters such as Slack.
func (s *Service) SubmitUserMessage(ctx context.Context, input UserMessageInput) (UserMessageResult, error) {
	var (
		sess persistence.Session
		err  error
	)
	if input.SessionID != "" {
		sess, err = s.Sessions.Get(ctx, input.SessionID)
	} else {
		sess, err = s.ResolveConversation(ctx, input.Conversation)
	}
	if err != nil {
		return UserMessageResult{}, err
	}
	stored, err := s.Sessions.AppendMessage(ctx, sess.ID, session.AppendInput{
		Role:          persistence.MessageRoleUser,
		Content:       input.Content,
		CorrelationID: input.CorrelationID,
		Metadata:      input.Metadata,
	})
	if err != nil {
		return UserMessageResult{}, err
	}
	s.PublishMessage(stored)
	if strings.TrimSpace(sess.ProjectName) == "" {
		sess, err = s.handlePendingProjectSelection(ctx, sess, stored, input.Content)
		if err != nil {
			return UserMessageResult{}, err
		}
		return UserMessageResult{Session: sess, Message: stored}, nil
	}
	if input.Async {
		s.ScheduleUserMessage(sess.ID, stored)
	} else {
		s.HandleUserMessage(ctx, sess.ID, stored)
	}
	return UserMessageResult{Session: sess, Message: stored}, nil
}

func (s *Service) handlePendingProjectSelection(ctx context.Context, sess persistence.Session, userMessage persistence.Message, content string) (persistence.Session, error) {
	projects, err := s.listProjects()
	if err != nil {
		return persistence.Session{}, err
	}
	var reply string
	if len(projects) == 0 {
		reply = "Nenhum project cadastrado. Cadastre um project antes de continuar esta conversa."
	} else if selected, ok := selectProject(projects, content); ok {
		bound, err := s.Sessions.BindProject(ctx, sess.ID, selected.Name)
		if err != nil {
			return persistence.Session{}, err
		}
		reply = fmt.Sprintf("Project `%s` vinculado a esta conversa.", bound.ProjectName)
		sess = bound
	} else {
		reply = "Escolha um project para esta conversa: " + projectNames(projects)
	}
	assistant, err := s.Sessions.AppendMessage(ctx, sess.ID, session.AppendInput{
		Role:          persistence.MessageRoleAssistant,
		Content:       reply,
		CorrelationID: userMessage.CorrelationID,
	})
	if err != nil {
		return persistence.Session{}, err
	}
	s.PublishMessage(assistant)
	return sess, nil
}

func (s *Service) listProjects() ([]projectChoice, error) {
	if s == nil || s.Projects == nil {
		return nil, errors.New("agentchannel: Projects is required for project selection")
	}
	projects, err := s.Projects.List()
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	choices := make([]projectChoice, 0, len(projects))
	for _, project := range projects {
		if strings.TrimSpace(project.Name) == "" {
			continue
		}
		choices = append(choices, projectChoice{Name: project.Name})
	}
	sort.Slice(choices, func(i, j int) bool {
		return choices[i].Name < choices[j].Name
	})
	return choices, nil
}

type projectChoice struct {
	Name string
}

func selectProject(projects []projectChoice, content string) (projectChoice, bool) {
	selection := strings.TrimSpace(content)
	for _, project := range projects {
		if project.Name == selection {
			return project, true
		}
	}
	for _, project := range projects {
		if strings.EqualFold(project.Name, selection) {
			return project, true
		}
	}
	return projectChoice{}, false
}

func projectNames(projects []projectChoice) string {
	names := make([]string, 0, len(projects))
	for _, project := range projects {
		names = append(names, project.Name)
	}
	return strings.Join(names, ", ")
}

// PublishMessage emits a persisted message to interested channel adapters.
func (s *Service) PublishMessage(message persistence.Message) {
	if s != nil && s.Events != nil {
		s.Events.Publish(message.SessionID, events.KindMessage, message, message.CorrelationID)
	}
}

// ScheduleUserMessage starts assistant processing for a user message in the
// background. Non-user messages and unconfigured agents are ignored.
func (s *Service) ScheduleUserMessage(sessionID string, userMessage persistence.Message) {
	if s == nil || s.ChatAgent == nil || userMessage.Role != persistence.MessageRoleUser {
		return
	}
	go s.HandleUserMessage(context.Background(), sessionID, userMessage)
}
