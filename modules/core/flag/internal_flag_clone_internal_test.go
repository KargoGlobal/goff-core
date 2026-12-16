package flag

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// roundTrip is what applyScheduledRolloutSteps used to take its copy with.
func roundTrip(t *testing.T, f *InternalFlag) (*InternalFlag, error) {
	t.Helper()
	data, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	var out *InternalFlag
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// utcTimes rewrites every time in f to UTC. The same instant read back through a round trip can carry a different
// *time.Location (a "+00:00" offset is written as "Z" and read as UTC); evaluation only compares and subtracts instants,
// so the tests compare instants, not Location objects.
func utcTimes(f *InternalFlag) {
	utc := func(p *time.Time) {
		if p != nil {
			*p = p.UTC()
		}
	}
	step := func(s *ProgressiveRolloutStep) {
		if s != nil {
			utc(s.Date)
		}
	}
	rule := func(r *Rule) {
		if r != nil && r.ProgressiveRollout != nil {
			step(r.ProgressiveRollout.Initial)
			step(r.ProgressiveRollout.End)
		}
	}
	if f.Experimentation != nil {
		utc(f.Experimentation.Start)
		utc(f.Experimentation.End)
	}
	rule(f.DefaultRule)
	if f.Rules != nil {
		for i := range *f.Rules {
			rule(&(*f.Rules)[i])
		}
	}
}

func sp(s string) *string { return &s }
func bp(b bool) *bool     { return &b }
func fp(f float64) *float64 {
	return &f
}
func ap(v any) *any { return &v }
func tp(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return &t
}

// fullFlag sets every field the copy has to carry, at the types a flag decoded from YAML or JSON has.
func fullFlag() *InternalFlag {
	return &InternalFlag{
		Variations: &map[string]*any{
			"str": ap("a"), "num": ap(3.5), "flag": ap(true), "null": nil,
			"obj": ap(map[string]any{"k": []any{"x", 1.0, nil, map[string]any{"deep": false}}}),
		},
		Rules: &[]Rule{
			{Name: sp("r1"), Query: sp(`{"==":[1,1]}`), VariationResult: sp("str"), Disable: bp(false)},
			{Name: sp("r2"), Percentages: &map[string]float64{"str": 30, "num": 70}},
			{Name: sp("r3"), ProgressiveRollout: &ProgressiveRollout{
				Initial: &ProgressiveRolloutStep{Variation: sp("str"), Percentage: fp(0), Date: tp("2026-01-01T00:00:00Z")},
				End:     &ProgressiveRolloutStep{Variation: sp("num"), Percentage: fp(100), Date: tp("2026-02-01T00:00:00Z")},
			}},
		},
		BucketingKey:    sp("userId"),
		DefaultRule:     &Rule{VariationResult: sp("str")},
		Experimentation: &ExperimentationRollout{Start: tp("2026-01-01T00:00:00Z"), End: tp("2026-12-01T00:00:00Z")},
		TrackEvents:     bp(true),
		Disable:         bp(false),
		Version:         sp("1.2.3"),
		Metadata:        &map[string]any{"team": "kraken", "n": 2.0, "tags": []any{"a", "b"}, "nested": map[string]any{"x": 1.0}},
	}
}

func TestCloneForScheduleMatchesJSONRoundTrip(t *testing.T) {
	t.Parallel()
	cases := map[string]func() *InternalFlag{
		"every field": fullFlag,
		"nothing set": func() *InternalFlag { return &InternalFlag{} },
		"empty containers": func() *InternalFlag {
			return &InternalFlag{
				Variations: &map[string]*any{}, Rules: &[]Rule{}, Metadata: &map[string]any{},
				DefaultRule: &Rule{Percentages: &map[string]float64{}},
			}
		},
		"pointers to nil containers": func() *InternalFlag {
			var m map[string]*any
			var r []Rule
			var md map[string]any
			var pc map[string]float64
			return &InternalFlag{Variations: &m, Rules: &r, Metadata: &md, DefaultRule: &Rule{Percentages: &pc}}
		},
		"int and int64 variation values": func() *InternalFlag {
			return &InternalFlag{Variations: &map[string]*any{"i": ap(7), "i64": ap(int64(8)), "i32": ap(int32(9))}}
		},
		"zero-valued strings and empty slices": func() *InternalFlag {
			return &InternalFlag{
				Version: sp(""), BucketingKey: sp(""), Rules: &[]Rule{{Name: sp(""), Query: sp(""), VariationResult: sp("")}},
				Metadata: &map[string]any{"empty": "", "list": []any{}, "obj": map[string]any{}},
			}
		},
		"time with an offset and sub-second": func() *InternalFlag {
			return &InternalFlag{Experimentation: &ExperimentationRollout{Start: tp("2026-03-04T05:06:07.123456789+02:00")}}
		},
		"progressive rollout with only an initial step": func() *InternalFlag {
			return &InternalFlag{Rules: &[]Rule{{ProgressiveRollout: &ProgressiveRollout{Initial: &ProgressiveRolloutStep{Percentage: fp(5)}}}}}
		},
		"scheduled flag, steps shared": func() *InternalFlag {
			f := fullFlag()
			f.Scheduled = &[]ScheduledStep{
				{Date: tp("2026-01-15T00:00:00Z"), InternalFlag: InternalFlag{Rules: &[]Rule{{Name: sp("r1"), VariationResult: sp("num")}}}},
			}
			return f
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := mk()
			want, err := roundTrip(t, f)
			require.NoError(t, err)

			got, _, ok := cloneForSchedule(f, nil)
			require.True(t, ok, "the typed copy must handle this flag")
			// Scheduled is compared separately: the round trip copies the steps, the typed copy shares them.
			wantNoSched, gotNoSched := *want, got
			wantNoSched.Scheduled, gotNoSched.Scheduled = nil, nil
			utcTimes(&wantNoSched)
			utcTimes(&gotNoSched)
			assert.Equal(t, wantNoSched, gotNoSched)
			assert.Equal(t, f.Scheduled, got.Scheduled)
		})
	}
}

// The copy must be private: writing into it, the way the merge does, must not reach the original.
func TestCloneForScheduleIsIndependentOfTheOriginal(t *testing.T) {
	t.Parallel()
	f := fullFlag()
	before, err := roundTrip(t, f)
	require.NoError(t, err)

	got, _, ok := cloneForSchedule(f, nil)
	require.True(t, ok)
	(*got.Variations)["str"] = ap("changed")
	(*got.Variations)["obj"] = ap("replaced")
	rules := *got.Rules
	*rules[0].Name = "renamed"
	*rules[0].Query = "q"
	(*rules[1].Percentages)["str"] = 99
	*rules[2].ProgressiveRollout.Initial.Variation = "v"
	*rules[2].ProgressiveRollout.End.Date = time.Unix(0, 0)
	*got.DefaultRule.VariationResult = "d"
	*got.Disable = true
	*got.Version = "9"
	*got.Experimentation.Start = time.Unix(0, 0)
	(*got.Metadata)["team"] = "other"
	(*got.Metadata)["tags"].([]any)[0] = "z"
	(*got.Metadata)["nested"].(map[string]any)["x"] = 5.0

	after, err := roundTrip(t, f)
	require.NoError(t, err)
	assert.Equal(t, before, after, "the original flag must be untouched")
}

// Values the typed copy cannot reproduce faithfully are refused, so the caller keeps using the round trip for them.
func TestCloneForScheduleRefusesWhatARoundTripChanges(t *testing.T) {
	t.Parallel()
	bad := "bad\xffutf8"
	cases := map[string]*InternalFlag{
		"invalid utf-8 in a rule":      {Rules: &[]Rule{{Name: &bad}}},
		"invalid utf-8 in a key":       {Metadata: &map[string]any{bad: 1.0}},
		"invalid utf-8 in a value":     {Metadata: &map[string]any{"k": bad}},
		"NaN percentage":               {DefaultRule: &Rule{Percentages: &map[string]float64{"a": math.NaN()}}},
		"infinite rollout percentage":  {Rules: &[]Rule{{ProgressiveRollout: &ProgressiveRollout{Initial: &ProgressiveRolloutStep{Percentage: fp(math.Inf(1))}}}}},
		"unknown variation value type": {Variations: &map[string]*any{"c": ap(make(chan int))}},
		"struct variation value":       {Variations: &map[string]*any{"s": ap(struct{ A int }{1})}},
		"NaN float variation":          {Variations: &map[string]*any{"f": ap(math.NaN())}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, ok := cloneForSchedule(f, nil)
			assert.False(t, ok)
		})
	}

	t.Run("a year JSON cannot write", func(t *testing.T) {
		t.Parallel()
		far := time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC)
		_, _, ok := cloneForSchedule(&InternalFlag{Experimentation: &ExperimentationRollout{Start: &far}}, nil)
		assert.False(t, ok)
	})
}

func deepNest(n int) any {
	var v any = "leaf"
	for range n {
		v = map[string]any{"k": v}
	}
	return v
}

// The steps that are due are copied too, because the merge writes into the rules and variations they carry.
func TestCloneForScheduleCopiesDueSteps(t *testing.T) {
	t.Parallel()
	step := ScheduledStep{
		Date: tp("2026-01-15T00:00:00Z"),
		InternalFlag: InternalFlag{
			Rules:      &[]Rule{{Name: sp("r1"), VariationResult: sp("num")}},
			Variations: &map[string]*any{"extra": ap("e")},
		},
	}
	f := fullFlag()
	_, steps, ok := cloneForSchedule(f, []ScheduledStep{step})
	require.True(t, ok)
	require.Len(t, steps, 1)
	assert.Equal(t, step.Date.UTC(), steps[0].Date.UTC())

	*(*steps[0].Rules)[0].VariationResult = "changed"
	(*steps[0].Variations)["extra"] = ap("changed")
	assert.Equal(t, "num", *(*step.Rules)[0].VariationResult, "the original step is untouched")
	assert.Equal(t, "e", *(*step.Variations)["extra"])
}

// The merged result must not depend on how the copy was taken: for flags with schedules, the flag the typed copy
// produces must equal the one the old round trip produced, at every date.
func TestApplyScheduledRolloutStepsMatchesRoundTripCopy(t *testing.T) {
	t.Parallel()
	base := func() *InternalFlag {
		f := fullFlag()
		f.Scheduled = &[]ScheduledStep{
			{Date: tp("2026-01-10T00:00:00Z"), InternalFlag: InternalFlag{
				Rules:       &[]Rule{{Name: sp("r1"), VariationResult: sp("num"), Disable: bp(true)}, {Name: sp("new"), VariationResult: sp("str")}},
				Variations:  &map[string]*any{"added": ap("x")},
				DefaultRule: &Rule{VariationResult: sp("num")},
			}},
			{Date: tp("2026-02-10T00:00:00Z"), InternalFlag: InternalFlag{
				Rules:       &[]Rule{{Name: sp("r2"), Percentages: &map[string]float64{"str": 90, "num": -1}}},
				Disable:     bp(true),
				TrackEvents: bp(false),
				Version:     sp("2.0.0"),
			}},
			{Date: tp("2026-03-10T00:00:00Z"), InternalFlag: InternalFlag{
				Rules:           &[]Rule{{Name: sp("r3"), ProgressiveRollout: &ProgressiveRollout{End: &ProgressiveRolloutStep{Percentage: fp(50)}}}},
				Experimentation: &ExperimentationRollout{End: tp("2026-09-01T00:00:00Z")},
			}},
		}
		return f
	}
	for _, at := range []string{"2025-12-01T00:00:00Z", "2026-01-10T00:00:00Z", "2026-01-20T00:00:00Z", "2026-02-15T00:00:00Z", "2026-04-01T00:00:00Z"} {
		date := *tp(at)
		// reference: the previous implementation, a JSON round trip then the same merge
		ref := base()
		refCopy, err := roundTrip(t, ref)
		require.NoError(t, err)
		refGot := mergeDue(refCopy, ref, date)

		got, err := base().applyScheduledRolloutSteps(date)
		require.NoError(t, err)
		gotNoSched, refNoSched := *got, *refGot
		gotNoSched.Scheduled, refNoSched.Scheduled = nil, nil
		utcTimes(&gotNoSched)
		utcTimes(&refNoSched)
		assert.Equal(t, refNoSched, gotNoSched, "merged flag at %s", at)
	}
}

// mergeDue is the merge half of applyScheduledRolloutSteps, applied to a copy taken the old way.
func mergeDue(flagCopy, orig *InternalFlag, date time.Time) *InternalFlag {
	var due []ScheduledStep
	for _, step := range *orig.Scheduled {
		if step.Date != nil && !step.Date.After(date) {
			due = append(due, step)
		}
	}
	for i := range due {
		for j := i + 1; j < len(due); j++ {
			if due[j].Date.Before(*due[i].Date) {
				due[i], due[j] = due[j], due[i]
			}
		}
	}
	for _, steps := range due {
		flagCopy.Rules = MergeSetOfRules(flagCopy.GetRules(), steps.GetRules())
		if steps.Disable != nil {
			flagCopy.Disable = steps.Disable
		}
		if steps.TrackEvents != nil {
			flagCopy.TrackEvents = steps.TrackEvents
		}
		if steps.DefaultRule != nil {
			flagCopy.DefaultRule.MergeRules(*steps.DefaultRule)
		}
		if steps.Variations != nil {
			for k, v := range steps.GetVariations() {
				flagCopy.GetVariations()[k] = v
			}
		}
		if steps.Version != nil {
			flagCopy.Version = steps.Version
		}
		if steps.Experimentation != nil {
			if flagCopy.Experimentation == nil {
				flagCopy.Experimentation = &ExperimentationRollout{}
			}
			if steps.Experimentation.Start != nil {
				flagCopy.Experimentation.Start = steps.Experimentation.Start
			}
			if steps.Experimentation.End != nil {
				flagCopy.Experimentation.End = steps.Experimentation.End
			}
		}
	}
	return flagCopy
}

// FuzzCloneForScheduleMatchesRoundTrip: for any flag that decodes, a copy the typed cloner accepts must equal what the
// JSON round trip produces; a flag it refuses is the round trip's to copy.
func FuzzCloneForScheduleMatchesRoundTrip(f *testing.F) {
	for _, seed := range []string{
		`{"variations":{"a":1,"b":"x","c":null,"d":{"k":[1,2,{"z":true}]}},"defaultRule":{"variation":"a"}}`,
		`{"variations":{"a":true,"b":false},"targeting":[{"name":"r","query":"q","percentage":{"a":50,"b":50},"disable":true}],"defaultRule":{"variation":"a"},"metadata":{"m":[1,"2",null]}}`,
		`{"variations":{"a":1},"defaultRule":{"progressiveRollout":{"initial":{"variation":"a","percentage":0,"date":"2026-01-01T00:00:00Z"},"end":{"percentage":100,"date":"2026-02-01T00:00:00+02:00"}}},"experimentation":{"start":"2026-01-01T00:00:00Z"},"trackEvents":false,"version":"1"}`,
		`{"variations":{"a":1},"defaultRule":{"variation":"a"},"scheduledRollout":[{"date":"2026-01-01T00:00:00Z","targeting":[{"name":"r","variation":"a"}]}]}`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, flagJSON string) {
		var in InternalFlag
		if json.Unmarshal([]byte(flagJSON), &in) != nil {
			return
		}
		want, err := roundTrip(t, &in)
		if err != nil {
			return
		}
		got, _, ok := cloneForSchedule(&in, nil)
		if !ok {
			return
		}
		wantNoSched, gotNoSched := *want, got
		wantNoSched.Scheduled, gotNoSched.Scheduled = nil, nil
		utcTimes(&wantNoSched)
		utcTimes(&gotNoSched)
		assert.Equal(t, wantNoSched, gotNoSched)
	})
}

// kargo.2's asJSONData has no depth limit (kargo.4 added one), so a deeply nested metadata value is copied, not
// refused. The copy must still equal what the round trip makes of it.
func TestCloneForScheduleDeepMetadataMatchesRoundTrip(t *testing.T) {
	t.Parallel()
	f := &InternalFlag{Metadata: &map[string]any{"n": deepNest(150)}}
	want, err := roundTrip(t, f)
	require.NoError(t, err)
	got, _, ok := cloneForSchedule(f, nil)
	require.True(t, ok)
	assert.Equal(t, want.Metadata, got.Metadata)
}
