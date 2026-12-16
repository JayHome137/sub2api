package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type scheduledTestPlanHandlerRepoStub struct {
	service.ScheduledTestPlanRepository
	plan *service.ScheduledTestPlan
}

func (r *scheduledTestPlanHandlerRepoStub) GetByID(context.Context, int64) (*service.ScheduledTestPlan, error) {
	if r.plan == nil {
		return nil, errors.New("plan not found")
	}
	copyPlan := *r.plan
	return &copyPlan, nil
}

func (r *scheduledTestPlanHandlerRepoStub) Update(_ context.Context, plan *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	copyPlan := *plan
	r.plan = &copyPlan
	return &copyPlan, nil
}

func TestScheduledTestHandlerUpdateRequiresExplicitCandyAnswerWhenCleared(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &scheduledTestPlanHandlerRepoStub{
		plan: &service.ScheduledTestPlan{
			ID:                    37,
			AccountID:             3995,
			ModelID:               "gpt-6.3-astra",
			PromptText:            service.DefaultScheduledTestCandyPrompt,
			CronExpression:        "*/30 * * * *",
			Enabled:               true,
			MaxResults:            100,
			QualityCheckEnabled:   true,
			QualityMode:           service.ScheduledTestQualityModeCandy,
			QualityExpectedAnswer: "21",
		},
	}
	handler := NewScheduledTestHandler(service.NewScheduledTestService(repo, nil))
	router := gin.New()
	router.PUT("/admin/scheduled-test-plans/:id", handler.Update)

	// Omitting quality_expected_answer in a partial update keeps the configured value.
	partialReq := httptest.NewRequest(http.MethodPut, "/admin/scheduled-test-plans/37", bytes.NewBufferString(`{"enabled":false}`))
	partialReq.Header.Set("Content-Type", "application/json")
	partialRec := httptest.NewRecorder()
	router.ServeHTTP(partialRec, partialReq)
	require.Equal(t, http.StatusOK, partialRec.Code)
	var updated service.ScheduledTestPlan
	require.NoError(t, json.Unmarshal(partialRec.Body.Bytes(), &updated))
	require.Equal(t, "21", updated.QualityExpectedAnswer)
	require.False(t, updated.Enabled)

	// Explicitly clearing quality_expected_answer must fail validation instead of keeping the old value or falling back to a default.
	clearReq := httptest.NewRequest(http.MethodPut, "/admin/scheduled-test-plans/37", bytes.NewBufferString(`{"quality_expected_answer":""}`))
	clearReq.Header.Set("Content-Type", "application/json")
	clearRec := httptest.NewRecorder()
	router.ServeHTTP(clearRec, clearReq)
	require.Equal(t, http.StatusBadRequest, clearRec.Code)
	require.Equal(t, "21", repo.plan.QualityExpectedAnswer)
}
