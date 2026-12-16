package main

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/zjz-connect/ios-ota/internal/linkcore"
)

type adjustGoal struct {
	goalPage
	Label    string `json:"label"`
	Value    *int32 `json:"value"`
	Increase string `json:"increase"`
	Decrease string `json:"decrease"`
	MaxSteps *int   `json:"max_steps,omitempty"`
}

func (p adjustGoal) valid() bool {
	return p.Value != nil && goalBound(p.MaxSteps) > 0 && goalLabel(p.Label) &&
		goalLabel(p.Increase) && goalLabel(p.Decrease) && !sameGoalText(p.Increase, p.Decrease) &&
		!sameGoalText(p.Increase, p.Anchor) && !sameGoalText(p.Decrease, p.Anchor)
}

// Parse one whole OCR label. Never pair unrelated numbers with a nearby
// caption or reinterpret a decimal, a unit or a partial OCR match.
func (p adjustGoal) reading(o *observation) (element, int64, error) {
	var value int64
	var item element
	for _, el := range o.Items {
		s := normalized(el.Text)
		i := strings.LastIndexByte(s, ' ')
		if i <= 0 || !sameGoalText(s[:i], p.Label) {
			continue
		}
		n, err := strconv.ParseInt(s[i+1:], 10, 32)
		if err != nil || !usableLabel(el) {
			return element{}, 0, errors.New("value_unclear")
		}
		if item.Text != "" {
			return element{}, 0, errAmbiguous
		}
		item, value = el, n
	}
	if item.Text == "" {
		return element{}, 0, errMissing
	}
	return item, value, nil
}

func (p adjustGoal) run(ctx context.Context, j *localExecution) (element, error) {
	goal := int64(*p.Value)
	box := j.content()
	var prior *observation
	var next int64
	for {
		if err := j.onPage(); err != nil {
			return element{}, err
		}
		item, v, err := p.reading(j.screen)
		if err != nil {
			return element{}, err
		}
		if !containsLabel(box, item.Bounds) {
			return element{}, errors.New("value_outside_area")
		}
		if prior != nil && v != next {
			return element{}, errors.New("unexpected_value")
		}
		if v == goal {
			return item, nil
		}
		if max(goal-v, v-goal) > int64(goalBound(p.MaxSteps)-j.result.Taps) {
			return element{}, errors.New("step_limit")
		}
		button := p.Increase
		next = v + 1
		if v > goal {
			button = p.Decrease
			next = v - 1
		}
		target, err := goalItem(j.screen, button)
		if err != nil {
			return element{}, err
		}
		if !containsLabel(box, target.Bounds) || sameGoalText(target.Text, item.Text) {
			return element{}, errors.New("target_unavailable")
		}
		if prior != nil {
			if _, ok := sameLabel(prior, j.screen, selector{Text: button}); !ok {
				return element{}, errStale
			}
		}
		prior = j.screen
		if err = j.act(ctx, linkcore.VideoAction{Action: "tap", Point: target.Bounds.center()}); err != nil {
			return element{}, err
		}
	}
}
