package service

import "testing"

func TestAssessScheduledCandyQuality(t *testing.T) {
	tests := []struct {
		name     string
		response string
		expected string
		status   string
	}{
		{name: "matching answer", response: "21", expected: "21", status: "success"},
		{name: "matching answer phrase", response: "答案是 21 个", expected: "21", status: "success"},
		{name: "matching leading answer with parens", response: " 21个（圆形9个，五角星形12个）。", expected: "21", status: "success"},
		{name: "matching leading answer with unit variants", response: " 21颗（圆形9颗，五角星形12颗）。", expected: "21", status: "success"},
		{name: "matching leading answer with cue inside parens", response: "21个（圆形取出9个，五角星形取出12个）。", expected: "21", status: "success"},
		{name: "wrong leading answer with parens", response: " 21个（圆形9个，五角星形12个）。", expected: "29", status: "degraded"},
		{name: "matching boxed latex answer", response: "分析省略。\n\\[\n\\boxed{21\\text{个}}\n\\]", expected: "21", status: "success"},
		{name: "matching boxed text-wrapped answer", response: "\\boxed{\\text{21 个}}", expected: "21", status: "success"},
		{name: "final selection wins", response: "如果不允许选择，答案是 **29 个**。\n### 可以按形状选择：21 个", expected: "21", status: "success"},
		{name: "matching conditional answer among alternatives", response: "若允许凭手感区分形状，答案是 21 个。如果只能随机取出，则答案是 29 个。", expected: "21", status: "success"},
		{name: "all conditional answers are wrong", response: "若允许凭手感区分形状，答案是 22 个。如果只能随机取出，则答案是 29 个。", expected: "21", status: "degraded"},
		{name: "wrong answer", response: "20", expected: "21", status: "degraded"},
		{name: "ambiguous explanation", response: "苹果 7，桃子 9，答案是 21", expected: "21", status: "success"},
		{name: "table echo remains inconclusive", response: "苹果 7，桃子 9，西瓜 8", expected: "21", status: "unknown"},
		{name: "bare number list remains inconclusive", response: "7 9 8", expected: "21", status: "unknown"},
		{name: "empty answer", response: "", expected: "21", status: "unknown"},
		{name: "empty expected answer", response: "21", expected: "", status: "unknown"},
		{name: "custom expected 29 still supported", response: "答案是 29 个", expected: "29", status: "success"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, _ := assessScheduledCandyQuality(tc.response, tc.expected)
			if status != tc.status {
				t.Fatalf("status=%q, want %q", status, tc.status)
			}
		})
	}
}

func TestHasConsecutiveDegradedResultsForModeIgnoresPreviousMode(t *testing.T) {
	results := []*ScheduledTestResult{
		{Status: "degraded", QualityMode: ScheduledTestQualityModeCandy},
		{Status: "degraded", QualityMode: ScheduledTestQualityModeCandy},
	}
	if !hasConsecutiveDegradedResultsForMode(results, ScheduledTestQualityModeCandy) {
		t.Fatal("two degraded candy results should count")
	}
	results[1].QualityMode = ScheduledTestQualityModePelican
	if hasConsecutiveDegradedResultsForMode(results, ScheduledTestQualityModeCandy) {
		t.Fatal("switching mode should reset the consecutive failure guard")
	}
}
