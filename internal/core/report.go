package core

import "slices"

// Report is the machine readable view of a project, for scripts and agents.
type Report struct {
	Name          string            `json:"name"`
	Path          string            `json:"path"`
	Stack         []string          `json:"stack"`
	Description   string            `json:"description,omitempty"`
	Running       bool              `json:"running"`
	Approved      []string          `json:"approved_commands"`
	Commands      map[string]string `json:"commands"`
	Background    []Background      `json:"background"`
	Listening     []PortUse         `json:"listening"`
	Containers    []string          `json:"running_containers"`
	ExpectedPorts []int             `json:"expected_ports"`
	Conflicts     []Conflict        `json:"port_conflicts"`
	Warnings      []string          `json:"warnings"`
	Git           *GitReport        `json:"git,omitempty"`
	Notes         string            `json:"notes,omitempty"`
}

type Background struct {
	Command string `json:"command"`
	State   string `json:"state"`
	Log     string `json:"log"`
}

type PortUse struct {
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	Process string `json:"process"`
	Project string `json:"project,omitempty"`
	Dir     string `json:"dir,omitempty"`
}

type GitReport struct {
	Branch  string `json:"branch"`
	Changed int    `json:"changed_files"`
	Ahead   int    `json:"ahead"`
	Behind  int    `json:"behind"`
	// Hidden: the repository is not approved, so the counts are unknown.
	Hidden bool `json:"hidden"`
}

func approved(p Project) []string {
	out := []string{}
	a := loadTrust()[p.Path]
	if len(a.Commands) == 0 || a.Files != fingerprint(p.Path) {
		return out
	}
	for _, c := range p.Commands {
		if slices.Contains(a.Commands, key(c)) {
			out = append(out, c.Name)
		}
	}
	return out
}

func Ports(all []Project, ls []Listener) []PortUse {
	out := []PortUse{}
	for _, l := range ls {
		u := PortUse{Port: l.Port, PID: l.PID, Process: l.Proc, Dir: l.Dir}
		if i := Owner(all, l.Dir); i >= 0 {
			u.Project = all[i].Name
		}
		out = append(out, u)
	}
	return out
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// Describe builds reports for some of the projects in all. Full adds git and notes.
func Describe(all, some []Project, full bool) []Report {
	ls := Listeners()
	cs, _ := Containers()
	procs := Procs()
	out := []Report{}
	for _, p := range some {
		r := Report{Name: p.Name, Path: p.Path, Stack: orEmpty(p.Stack), Description: p.Desc, Approved: approved(p),
			Commands: map[string]string{}, Listening: []PortUse{}, Containers: []string{},
			ExpectedPorts: orEmpty(ExpectedPorts(p)), Conflicts: orEmpty(Conflicts(all, p, ls, cs)), Warnings: orEmpty(p.Warnings)}
		for _, c := range p.Commands {
			r.Commands[c.Name] = c.Run
		}
		r.Background = []Background{}
		for _, x := range AllProcs() {
			if Belongs(x.Dir, p.Path) {
				state := "running"
				if !x.Alive() {
					state = x.State()
				}
				r.Background = append(r.Background, Background{x.Command, state, x.Log})
			}
		}
		i := slices.IndexFunc(all, func(x Project) bool { return x.Path == p.Path })
		for _, u := range Ports(all, ls) {
			if j := Owner(all, u.Dir); i >= 0 && j == i {
				r.Listening = append(r.Listening, u)
			}
		}
		for _, c := range cs {
			if c.State == "running" && i >= 0 && Has(all, i, c) {
				r.Containers = append(r.Containers, c.Name)
			}
		}
		r.Running = len(r.Listening) > 0 || len(r.Containers) > 0 ||
			slices.ContainsFunc(procs, func(x Proc) bool { return Belongs(x.Dir, p.Path) })
		if full {
			if g := GitStatus(p.Path); g.Repo {
				r.Git = &GitReport{g.Branch, len(g.Changes), g.Ahead, g.Behind, g.Hidden}
			}
			r.Notes = ReadNote(p.Path)
		}
		out = append(out, r)
	}
	return out
}
