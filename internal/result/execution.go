package result

// RunEvidence and Run hold the launch and termination evidence (V19, V21).
type RunEvidence struct {
	Run     Run      `json:"run"`
	Failure *Failure `json:"failure,omitempty"`
}

type Run struct {
	Attempted bool `json:"attempted"`
	Launched  bool `json:"launched"`
	Exit      any  `json:"exit"`
	Trap      any  `json:"trap"`
	Signal    any  `json:"signal"`
	Timeout   bool `json:"timeout"`
	Stdout    any  `json:"stdout"`
	Stderr    any  `json:"stderr"`
}

// BenchEvidence and Bench hold the samples and protocol of each benchmark
// (V19, V22).
type BenchEvidence struct {
	Bench   []Bench  `json:"bench"`
	Failure *Failure `json:"failure,omitempty"`
}

type Bench struct {
	ID         string  `json:"id"`
	Target     string  `json:"target"`
	Build      string  `json:"build"`
	Unit       string  `json:"unit"`
	Units      int     `json:"units"`
	Batch      int     `json:"batch"`
	Warmup     int     `json:"warmup"`
	Checksum   string  `json:"checksum"`
	SamplesNS  []int64 `json:"samples_ns"`
	Stats      any     `json:"stats"`
	Allocation any     `json:"allocation"`
	Compare    any     `json:"compare"`
	Host       Host    `json:"host"`
}

type Host struct {
	CPU         any `json:"cpu"`
	OS          any `json:"os"`
	Clock       any `json:"clock"`
	Concurrency any `json:"concurrency"`
	Affinity    any `json:"affinity"`
	Power       any `json:"power"`
}
