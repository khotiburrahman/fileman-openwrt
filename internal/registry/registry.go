package registry

import (
	"net/http"
	"sync"
)

type ModuleInfo struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon"`
	Path  string `json:"path"`
}

type Module interface {
	Info() ModuleInfo
	Register(mux *http.ServeMux)
}

type Registry struct {
	mu      sync.RWMutex
	modules []Module
}

func New() *Registry {
	return &Registry{}
}

func (r *Registry) Register(m Module) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.modules = append(r.modules, m)
}

func (r *Registry) MountAll(mux *http.ServeMux) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, m := range r.modules {
		m.Register(mux)
	}
}

func (r *Registry) Infos() []ModuleInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ModuleInfo, 0, len(r.modules))
	for _, m := range r.modules {
		out = append(out, m.Info())
	}
	return out
}