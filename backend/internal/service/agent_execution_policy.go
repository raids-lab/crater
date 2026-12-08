package service

import (
	"context"
	"encoding/json"

	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

const (
	maxAgentConcurrentQueries = 8
	maxAgentStepSeconds       = 120
	maxAgentSummarySeconds    = 90
	minAgentQuerySeconds      = 20
)

// AgentExecutionPolicy is the platform policy captured once for each new Run.
type AgentExecutionPolicy struct {
	MaxSteps               int `json:"maxSteps" minimum:"2" maximum:"30"`
	MaxToolCalls           int `json:"maxToolCalls" minimum:"1" maximum:"60"`
	MaxRepeatedToolCalls   int `json:"maxRepeatedToolCalls" minimum:"1" maximum:"3"`
	MaxConcurrentToolCalls int `json:"maxConcurrentToolCalls" minimum:"1" maximum:"8"`
	TotalTimeoutSeconds    int `json:"totalTimeoutSeconds" minimum:"60" maximum:"240"`
	StepTimeoutSeconds     int `json:"stepTimeoutSeconds" minimum:"5" maximum:"120"`
	SummaryReserveSeconds  int `json:"summaryReserveSeconds" minimum:"10" maximum:"90"`
}

func DefaultAgentExecutionPolicy() AgentExecutionPolicy {
	return AgentExecutionPolicy{
		MaxSteps: 10, MaxToolCalls: 20, MaxRepeatedToolCalls: 2, MaxConcurrentToolCalls: 4,
		TotalTimeoutSeconds: 240, StepTimeoutSeconds: 90, SummaryReserveSeconds: 40,
	}
}

func (p AgentExecutionPolicy) Validate() error {
	switch {
	case p.MaxSteps < 2 || p.MaxSteps > 30:
		return bizerr.BadRequest.ParameterError.New("maxSteps must be between 2 and 30")
	case p.MaxToolCalls < 1 || p.MaxToolCalls > 60:
		return bizerr.BadRequest.ParameterError.New("maxToolCalls must be between 1 and 60")
	case p.MaxRepeatedToolCalls < 1 || p.MaxRepeatedToolCalls > min(3, p.MaxToolCalls):
		return bizerr.BadRequest.ParameterError.New("maxRepeatedToolCalls must be between 1 and 3 and within maxToolCalls")
	case p.MaxConcurrentToolCalls < 1 || p.MaxConcurrentToolCalls > min(maxAgentConcurrentQueries, p.MaxToolCalls):
		return bizerr.BadRequest.ParameterError.New("maxConcurrentToolCalls must be between 1 and 8 and within maxToolCalls")
	case p.TotalTimeoutSeconds < 60 || p.TotalTimeoutSeconds > 240:
		return bizerr.BadRequest.ParameterError.New("totalTimeoutSeconds must be between 60 and 240")
	case p.StepTimeoutSeconds < 5 || p.StepTimeoutSeconds > min(maxAgentStepSeconds, p.TotalTimeoutSeconds):
		return bizerr.BadRequest.ParameterError.New("stepTimeoutSeconds must be between 5 and 120 and within totalTimeoutSeconds")
	case p.SummaryReserveSeconds < 10 || p.SummaryReserveSeconds > min(maxAgentSummarySeconds, p.TotalTimeoutSeconds-minAgentQuerySeconds):
		return bizerr.BadRequest.ParameterError.New("summaryReserveSeconds must be between 10 and 90 and leave 20 seconds for queries")
	default:
		return nil
	}
}

func (s *ConfigService) GetAgentExecutionPolicy(ctx context.Context) (AgentExecutionPolicy, error) {
	configs, err := s.getConfigs(ctx, model.ConfigKeyAgentExecutionPolicy)
	if err != nil {
		return AgentExecutionPolicy{}, bizerr.Internal.DatabaseError.Wrap(err, "failed to read Agent execution policy")
	}
	raw, ok := configs[model.ConfigKeyAgentExecutionPolicy]
	if !ok {
		return DefaultAgentExecutionPolicy(), nil
	}
	var policy AgentExecutionPolicy
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return policy, bizerr.Internal.ServiceError.Wrap(err, "invalid stored Agent execution policy")
	}
	if err := policy.Validate(); err != nil {
		return policy, bizerr.Internal.ServiceError.Wrap(err, "invalid stored Agent execution policy")
	}
	return policy, nil
}

func (s *ConfigService) UpdateAgentExecutionPolicy(ctx context.Context, policy AgentExecutionPolicy) error {
	if err := policy.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return bizerr.Internal.ServiceError.Wrap(err, "failed to encode Agent execution policy")
	}
	err = s.q.SystemConfig.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value"}),
	}).Create(&model.SystemConfig{Key: model.ConfigKeyAgentExecutionPolicy, Value: string(raw)})
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "failed to save Agent execution policy")
	}
	return nil
}
