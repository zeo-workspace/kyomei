package quota

import "encoding/json"

// ExtraState is whether an account may be billed past its plan. Unknown is a
// state of its own: the endpoint said nothing, or the reading was written by a
// kyomei older than 0.11.0, which kept "off" and "not reported" alike.
type ExtraState string

// The states of ExtraState. The unknown one is empty so that it is what a
// reading without the field decodes to.
const (
	ExtraUnknown ExtraState = ""
	ExtraOn      ExtraState = "on"
	ExtraOff     ExtraState = "off"
)

func (s ExtraState) String() string {
	if s == ExtraUnknown {
		return "unknown"
	}

	return string(s)
}

// ExtraUsage is the reading's state. An older reading that carries the paid
// amounts was on, whatever the missing field says.
func (r *Reading) ExtraUsage() ExtraState {
	switch {
	case r == nil:
		return ExtraUnknown
	case r.Extra != nil:
		return ExtraOn
	default:
		return r.ExtraState
	}
}

// parseExtra reads the endpoint's extra_usage. The amounts are optional: an
// account with it on and no amount yet is on all the same.
func parseExtra(raw json.RawMessage) (ExtraState, *Extra) {
	var extra rawExtra
	if len(raw) == 0 || json.Unmarshal(raw, &extra) != nil || extra.IsEnabled == nil {
		return ExtraUnknown, nil
	}
	if !*extra.IsEnabled {
		return ExtraOff, nil
	}
	if extra.UsedCredits == nil || extra.Utilization == nil {
		return ExtraOn, nil
	}
	e := &Extra{Used: *extra.UsedCredits / 100, Percent: *extra.Utilization, Currency: extra.Currency, ResetsAt: parseTime(extra.ResetsAt)}
	if extra.MonthlyLimit == nil {
		e.Unlimited = true
	} else {
		e.Limit = *extra.MonthlyLimit / 100
	}
	if e.Currency == "" {
		e.Currency = "USD"
	}

	return ExtraOn, e
}
