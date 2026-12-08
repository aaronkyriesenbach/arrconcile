package manifest

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

type KeyNorm int

const (
	NormName KeyNorm = iota
	NormPath
	NormExact
)

func (n KeyNorm) Apply(s string) string {
	s = strings.TrimSpace(s)
	switch n {
	case NormName:
		return strings.ToLower(s)
	case NormPath:
		if s == "" {
			return s
		}
		return path.Clean(s)
	}
	return s
}

type Kind int

const (
	Collection Kind = iota
	Singleton
)

func (k Kind) String() string {
	if k == Singleton {
		return "singleton"
	}
	return "collection"
}

type State struct {
	Field   string
	Actions map[string]string
}

type Resource struct {
	Name         string
	Path         string
	Kind         Kind
	Description  string
	ListKey      string
	ViewPath     string
	Key          string
	KeyNorm      KeyNorm
	KeyView      string
	NullAsZero   []string
	IDField      string
	CreateOnly   bool
	UpdateOnly   bool
	NoDelete     bool
	NoCreate     bool
	Preset       string
	Immutable    []string
	Secrets      []string
	Extra        []string
	State        *State
	Refs         map[string]string
	ItemPath     string
	SpecItemPath string
	Detail       bool
	ReadOnly     []string
	PartialPut   bool
	Extend       *Extend
	Aliases      map[string]Alias
}

type Alias struct {
	View   string
	Values map[string]string
}

type Extend struct {
	Field   string
	Patch   string
	Inherit []string
}

func (r *Resource) NormKey(s string) string {
	return r.KeyNorm.Apply(s)
}

func (r *Resource) KeyViewPath() string {
	if r.KeyView != "" {
		return r.KeyView
	}
	return r.Key
}

func (r *Resource) ID() string {
	if r.IDField != "" {
		return r.IDField
	}
	return "id"
}

func (r *Resource) IsSecret(field string) bool {
	for _, s := range r.Secrets {
		if s == field {
			return true
		}
	}
	return false
}

func (r *Resource) IsImmutable(field string) bool {
	for _, s := range r.Immutable {
		if s == field {
			return true
		}
	}
	return false
}

type Registry struct {
	byName map[string]*Resource
	order  []*Resource
}

func NewRegistry(list []Resource) (*Registry, error) {
	reg := &Registry{byName: map[string]*Resource{}}
	for i := range list {
		r := &list[i]
		if r.Name == "" || r.Path == "" {
			return nil, fmt.Errorf("manifest entry %d lacks name or path", i)
		}
		if _, dup := reg.byName[r.Name]; dup {
			return nil, fmt.Errorf("manifest has duplicate resource %q", r.Name)
		}
		if r.Kind == Collection && r.Key == "" {
			return nil, fmt.Errorf("collection %q lacks a key field", r.Name)
		}
		for field, target := range r.Refs {
			t, ok := reg.byName[target]
			if !ok {
				return nil, fmt.Errorf("%s.%s refers to %q which is not defined before it", r.Name, field, target)
			}
			if t.Kind != Collection {
				return nil, fmt.Errorf("%s.%s refers to %q which is not a collection", r.Name, field, target)
			}
		}
		reg.byName[r.Name] = r
		reg.order = append(reg.order, r)
	}
	return reg, nil
}

func (g *Registry) Get(name string) (*Resource, bool) {
	r, ok := g.byName[name]
	return r, ok
}

func (g *Registry) Ordered() []*Resource {
	return g.order
}

func (g *Registry) Names() []string {
	names := make([]string, 0, len(g.byName))
	for n := range g.byName {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
