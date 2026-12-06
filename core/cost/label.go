package cost

// Label says where a figure came from (spec "Labels").
type Label string

const (
	LabelMeasured    Label = "measured"
	LabelEntered     Label = "entered"
	LabelEstimated   Label = "estimated"
	LabelUnavailable Label = "unavailable"
)
