package hostaudit

import "os"

func open(name string, flags int) (*os.File, error) { return os.OpenFile(name, flags, 0600) }

// lock does nothing: no gateway runs here.
func lock(*os.File) (func(), error) { return func() {}, nil }
