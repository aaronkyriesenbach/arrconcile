package engine

import (
	"encoding/json"
	"fmt"
	"strings"
)

type Change struct {
	Resource string   `json:"resource"`
	Key      string   `json:"key"`
	Op       string   `json:"op"`
	Details  []string `json:"details,omitempty"`
	Drift    bool     `json:"drift"`
}

type Problem struct {
	Resource string `json:"resource"`
	Key      string `json:"key,omitempty"`
	Message  string `json:"message"`
}

type Report struct {
	Applied  bool      `json:"applied"`
	Changes  []Change  `json:"changes"`
	Warnings []string  `json:"warnings,omitempty"`
	Errors   []Problem `json:"errors,omitempty"`
}

func (r *Report) Drift() int {
	n := 0
	for _, c := range r.Changes {
		if c.Drift {
			n++
		}
	}
	return n
}

func (r *Report) OK() bool {
	return len(r.Errors) == 0
}

func (r *Report) add(c Change) {
	r.Changes = append(r.Changes, c)
}

func label(resource, key string) string {
	if key == "" {
		return resource
	}
	return resource + "/" + key
}

func (c Change) symbol() string {
	switch c.Op {
	case "create":
		return "+"
	case "delete":
		return "-"
	case "resend":
		return "="
	}
	return "~"
}

func (r *Report) Text() string {
	var b strings.Builder
	for _, c := range r.Changes {
		fmt.Fprintf(&b, "%s %s", c.symbol(), label(c.Resource, c.Key))
		switch c.Op {
		case "create":
			b.WriteString(" (create)")
		case "delete":
			b.WriteString(" (delete)")
		case "resend":
			b.WriteString(" (secrets sent)")
		}
		b.WriteString("\n")
		for _, d := range c.Details {
			fmt.Fprintf(&b, "    %s\n", d)
		}
	}
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	for _, p := range r.Errors {
		fmt.Fprintf(&b, "error: %s: %s\n", label(p.Resource, p.Key), p.Message)
	}
	verb := "pending"
	if r.Applied {
		verb = "applied"
	}
	fmt.Fprintf(&b, "%d change(s) %s, %d warning(s), %d error(s)\n", r.Drift(), verb, len(r.Warnings), len(r.Errors))
	return b.String()
}

func (r *Report) JSON() (json.RawMessage, error) {
	if r.Changes == nil {
		r.Changes = []Change{}
	}
	return json.MarshalIndent(r, "", "  ")
}
