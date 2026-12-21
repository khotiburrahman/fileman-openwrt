package registry

import "net/http"

type MenuItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Href  string `json:"href"`
	Icon  string `json:"icon,omitempty"`
}

type Module interface {
	ID() string
	Menu() []MenuItem
	Register(mux *http.ServeMux)
}

type Registry struct {
	mods []Module
}

func New() *Registry {
	return &Registry{}
}

func (r *Registry) Add(m Module) {
	r.mods = append(r.mods, m)
}

func (r *Registry) Mount(mux *http.ServeMux) {
	for _, m := range r.mods {
		m.Register(mux)
	}
}

func (r *Registry) Menus() []MenuItem {
	out := make([]MenuItem, 0)
	for _, m := range r.mods {
		out = append(out, m.Menu()...)
	}
	return out
}
