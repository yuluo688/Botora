package host

import "os"

func openHostRead(path string) (*os.File, error) { return os.Open(path) }
