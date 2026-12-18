package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/igorzygin/go-chamber/internal/app"
	"github.com/igorzygin/go-chamber/internal/app/nativecore"
	"github.com/igorzygin/go-chamber/internal/domain"
)

type conversationRepo struct{ db *sql.DB }

func (s *Store) Conversations() nativecore.ConversationRepo { return conversationRepo{s.db} }
func (s *Store) NativeGoals() app.NativeGoalReader          { return conversationRepo{s.db} }

func (r conversationRepo) LoadGoal(ctx context.Context, id string) (*domain.Goal, error) {
	var body sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT json_extract(body, '$.Goal') FROM native_conversations WHERE id=?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || !body.Valid {
		return nil, err
	}
	var goal domain.Goal
	err = json.Unmarshal([]byte(body.String), &goal)
	return &goal, err
}

func (r conversationRepo) LoadTodos(ctx context.Context, id string) ([]domain.TodoItem, error) {
	var body sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT json_extract(body, '$.Todos') FROM native_conversations WHERE id=?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil || !body.Valid {
		return nil, err
	}
	var todos []domain.TodoItem
	err = json.Unmarshal([]byte(body.String), &todos)
	return todos, err
}
func (r conversationRepo) LoadConversation(ctx context.Context, id string) (domain.Conversation, error) {
	var body []byte
	err := r.db.QueryRowContext(ctx, `SELECT body FROM native_conversations WHERE id=?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Conversation{}, nativecore.ErrConversationNotFound
	}
	if err != nil {
		return domain.Conversation{}, err
	}
	var conv domain.Conversation
	if err = json.Unmarshal(body, &conv); err != nil {
		return conv, err
	}
	return conv, nil
}
func (r conversationRepo) SaveConversation(ctx context.Context, conv domain.Conversation) error {
	if conv.ID == "" {
		return errors.New("conversation ID required")
	}
	body, err := json.Marshal(conv)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO native_conversations(id,body) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body`, conv.ID, body)
	return err
}
