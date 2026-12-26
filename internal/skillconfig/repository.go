package skillconfig

// Repository is whether Claude sessions are given what a project's repository
// keeps for Claude. They are, unless the installation or the project says not.
type Repository struct {
	Off bool `json:"off,omitempty"`
	// Projects are the ones that decided for themselves.
	Projects map[string]bool `json:"projects,omitempty"`
}

func (r Repository) On(project string) bool {
	if on, ok := r.Projects[project]; ok {
		return on
	}
	return !r.Off
}

// SetRepository records the installation's default, or the decision of a
// project. A project without one follows the default again.
func SetRepository(root, project string, on *bool) (Repository, error) {
	var out Repository
	err := edit(root, func(c *Config) error {
		switch r := &c.Repository; {
		case project == "":
			r.Off = on != nil && !*on
		case on == nil:
			delete(r.Projects, project)
		default:
			if r.Projects == nil {
				r.Projects = map[string]bool{}
			}
			r.Projects[project] = *on
		}
		out = c.Repository
		return nil
	})
	return out, err
}

// RepositoryOn is what the manager last told this project.
func RepositoryOn(root string) (bool, error) {
	plan, err := loadPlan(root)
	return plan == nil || !plan.RepositoryOff, err
}
