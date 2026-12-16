package flag_test

import (
	"testing"
	"time"

	"github.com/thomaspoignant/go-feature-flag/modules/core/evaluation"
	"github.com/thomaspoignant/go-feature-flag/modules/core/ffcontext"
	"github.com/thomaspoignant/go-feature-flag/modules/core/flag"
)

func anyp(v any) *any { return &v }

// A scheduled flag in the shape of a routing flag: string variations, a default rule, one targeting rule and
// a scheduled rollout of three steps, two already due. Metadata and a few rules make the deep copy cost realistic.
func scheduledFlag() *flag.InternalFlag {
	q := `{"and":[{"==":[{"var":"dsp_id"},"25"]}]}`
	a := "a"
	n := "r1"
	t1, t2, t3 := time.Now().Add(-48*time.Hour), time.Now().Add(-24*time.Hour), time.Now().Add(240*time.Hour)
	step := func(date time.Time, v string) flag.ScheduledStep {
		return flag.ScheduledStep{
			Date: &date,
			InternalFlag: flag.InternalFlag{
				Rules: &[]flag.Rule{{Name: &n, VariationResult: &v}},
			},
		}
	}
	return &flag.InternalFlag{
		Variations:  &map[string]*any{"a": anyp("a"), "b": anyp("b")},
		DefaultRule: &flag.Rule{VariationResult: &a},
		Rules:       &[]flag.Rule{{Name: &n, Query: &q, VariationResult: &a}},
		Scheduled:   &[]flag.ScheduledStep{step(t1, "b"), step(t2, "a"), step(t3, "b")},
		Metadata:    &map[string]any{"team": "mle", "description": "x", "createdAt": "2026-11-11", "tags": []any{"MLP"}},
	}
}

func benchEval(b *testing.B, f *flag.InternalFlag) {
	b.ReportAllocs()
	ctx := ffcontext.NewEvaluationContextBuilder("req-1").AddCustom("dsp_id", "93").Build()
	for i := 0; i < b.N; i++ {
		_, _ = evaluation.Evaluate(f, "mlp-route", ctx, flag.Context{DefaultSdkValue: "a"}, "string", "a")
	}
}

func BenchmarkEvaluateScheduledFlag(b *testing.B) { benchEval(b, scheduledFlag()) }

// The same flag with no schedule: the floor the cache can reach.
func BenchmarkEvaluateUnscheduledFlag(b *testing.B) {
	f := scheduledFlag()
	f.Scheduled = nil
	benchEval(b, f)
}
