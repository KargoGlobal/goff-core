package flag

import (
	"math"
	"time"
	"unicode/utf8"
)

// flagCloner deep copies a flag the way a JSON round trip would, without the round trip.
//
// applyScheduledRolloutSteps needs a private copy of the flag it can merge steps into (issue #2256), and used to take it
// with json.Marshal and json.Unmarshal on every evaluation of a flag with a schedule, which dominated the cost of
// evaluating it. The copy has to behave like that round trip, so the cloner mirrors what it does to a value: variation
// and metadata values are normalized by asJSONData (an int becomes a float64, as the round trip would make it), a
// pointer to an empty map or slice stays a pointer to an empty one, and a pointer to a nil one becomes a nil pointer.
//
// Where it cannot mirror the round trip it marks itself bad and the caller falls back to the round trip: a string
// that is not valid UTF-8 (the round trip rewrites it), a NaN or infinite float (the round trip fails on it), a time
// outside the years JSON can write, or a value asJSONData does not know. A bad copy is never used.
type flagCloner struct {
	bad bool
}

func (c *flagCloner) str(p *string) *string {
	if p == nil {
		return nil
	}
	if !utf8.ValidString(*p) {
		c.bad = true
		return nil
	}
	s := *p
	return &s
}

func (c *flagCloner) boolean(p *bool) *bool {
	if p == nil {
		return nil
	}
	b := *p
	return &b
}

func (c *flagCloner) float(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		c.bad = true
	}
	return f
}

func (c *flagCloner) floatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	f := c.float(*p)
	return &f
}

// timePtr copies a time. A JSON round trip drops the monotonic reading and cannot write a year outside 0..9999.
func (c *flagCloner) timePtr(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	if y := p.Year(); y < 0 || y > 9999 {
		c.bad = true
		return nil
	}
	t := p.Round(0)
	return &t
}

// value normalizes one variation or metadata value as a JSON round trip would.
func (c *flagCloner) value(v any) any {
	d, ok := asJSONData(v, 0)
	if !ok {
		c.bad = true
	}
	return d
}

func (c *flagCloner) key(k string) string {
	if !utf8.ValidString(k) {
		c.bad = true
	}
	return k
}

func (c *flagCloner) variations(p *map[string]*any) *map[string]*any {
	if p == nil || *p == nil {
		return nil
	}
	out := make(map[string]*any, len(*p))
	for k, v := range *p {
		if v == nil || *v == nil {
			out[c.key(k)] = nil // null round trips to a nil pointer
			continue
		}
		d := c.value(*v)
		out[c.key(k)] = &d
	}
	return &out
}

func (c *flagCloner) metadata(p *map[string]any) *map[string]any {
	if p == nil || *p == nil {
		return nil
	}
	out := make(map[string]any, len(*p))
	for k, v := range *p {
		out[c.key(k)] = c.value(v)
	}
	return &out
}

func (c *flagCloner) percentages(p *map[string]float64) *map[string]float64 {
	if p == nil || *p == nil {
		return nil
	}
	out := make(map[string]float64, len(*p))
	for k, v := range *p {
		out[c.key(k)] = c.float(v)
	}
	return &out
}

func (c *flagCloner) progressiveStep(s *ProgressiveRolloutStep) *ProgressiveRolloutStep {
	if s == nil {
		return nil
	}
	return &ProgressiveRolloutStep{
		Variation:  c.str(s.Variation),
		Percentage: c.floatPtr(s.Percentage),
		Date:       c.timePtr(s.Date),
	}
}

func (c *flagCloner) progressive(p *ProgressiveRollout) *ProgressiveRollout {
	if p == nil {
		return nil
	}
	return &ProgressiveRollout{Initial: c.progressiveStep(p.Initial), End: c.progressiveStep(p.End)}
}

func (c *flagCloner) rule(r Rule) Rule {
	return Rule{
		Name:               c.str(r.Name),
		Query:              c.str(r.Query),
		VariationResult:    c.str(r.VariationResult),
		Percentages:        c.percentages(r.Percentages),
		ProgressiveRollout: c.progressive(r.ProgressiveRollout),
		Disable:            c.boolean(r.Disable),
	}
}

func (c *flagCloner) rules(p *[]Rule) *[]Rule {
	if p == nil || *p == nil {
		return nil
	}
	out := make([]Rule, len(*p))
	for i, r := range *p {
		out[i] = c.rule(r)
	}
	return &out
}

func (c *flagCloner) defaultRule(r *Rule) *Rule {
	if r == nil {
		return nil
	}
	out := c.rule(*r)
	return &out
}

func (c *flagCloner) experimentation(e *ExperimentationRollout) *ExperimentationRollout {
	if e == nil {
		return nil
	}
	return &ExperimentationRollout{Start: c.timePtr(e.Start), End: c.timePtr(e.End)}
}

// clone copies every field of f except Scheduled, which the caller sets: the copy of a flag with a schedule shares the
// original's steps (they are only read, the steps that are due are copied separately).
func (c *flagCloner) clone(f *InternalFlag) InternalFlag {
	return InternalFlag{
		Variations:      c.variations(f.Variations),
		Rules:           c.rules(f.Rules),
		BucketingKey:    c.str(f.BucketingKey),
		DefaultRule:     c.defaultRule(f.DefaultRule),
		Experimentation: c.experimentation(f.Experimentation),
		TrackEvents:     c.boolean(f.TrackEvents),
		Disable:         c.boolean(f.Disable),
		Version:         c.str(f.Version),
		Metadata:        c.metadata(f.Metadata),
	}
}

// cloneForSchedule returns a private copy of f (sharing f.Scheduled) and private copies of the given steps.
// It reports false when the copy would not match a JSON round trip.
func cloneForSchedule(f *InternalFlag, due []ScheduledStep) (InternalFlag, []ScheduledStep, bool) {
	c := &flagCloner{}
	flagCopy := c.clone(f)
	flagCopy.Scheduled = f.Scheduled
	steps := make([]ScheduledStep, len(due))
	for i, s := range due {
		steps[i] = ScheduledStep{InternalFlag: c.clone(&s.InternalFlag), Date: c.timePtr(s.Date)}
	}
	return flagCopy, steps, !c.bad
}
