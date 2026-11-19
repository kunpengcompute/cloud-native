package main

import "testing"

func TestSummarizeTargetMetrics(t *testing.T) {
	a := 10.0
	b := 20.0
	summary := SummarizeTarget([]Event{{DurationMS: a, Success: true}, {DurationMS: b, Success: true}, {Success: false}}, 3, 100)
	if summary.Success != 2 || summary.Failed != 1 || summary.AvgMS == nil || *summary.AvgMS != 15 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	if summary.Throughput != 20 {
		t.Fatalf("throughput = %v", summary.Throughput)
	}
}

func TestSummarizeTargetPreservesNotExecuted(t *testing.T) {
	result := SummarizeTarget([]Event{{Success: true}, {Success: false}}, 5, 100)
	if result.NotExecuted != 3 || result.SuccessRate != 0.2 {
		t.Fatalf("summary must account for planned but unexecuted requests: %+v", result)
	}
}
