package historypolicy

// AppliedKind is the record a session makes of the policy it records under: when
// it starts recording under one, and when that changes. Its sequence is where
// the policy takes effect. What is missing after it was not recorded because
// the policy said so, which is otherwise indistinguishable from never having
// happened.
const AppliedKind = "record_policy"

// Applied is what that record holds. Generation counts the policies a session
// has recorded under.
type Applied struct {
	Generation int `json:"generation"`
	// Overall is that the session is from before its limits and is kept without
	// them. See Policy.ApplyToExisting.
	Overall bool `json:"overall,omitempty"`
	RecordPolicy
}

// InForce is the policy with every category spelled out, which is what a record
// of it has to hold: a default may differ in the version that reads it.
func (p RecordPolicy) InForce() RecordPolicy {
	out := RecordPolicy{Disabled: p.Disabled, Categories: make(map[Category]CategoryPolicy, len(Categories))}
	for _, c := range Categories {
		v := p.For(c)
		v.Storage = p.Storage(c)
		out.Categories[c] = v
	}
	return out
}
