package projectconfig

// HostCommand reports a template that has a command run outside the container,
// with the Manager's hands: the Dev Container CLI's initializeCommand.
func (t *DefaultTemplate) HostCommand() bool {
	if t == nil {
		return false
	}
	cfg, err := templateConfig(t.Files["devcontainer.json"].Data)
	return err == nil && cfg["initializeCommand"] != nil
}
