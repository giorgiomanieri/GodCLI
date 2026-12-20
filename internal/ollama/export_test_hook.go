package ollama

// SetExeForTest makes Exe return path, for other packages' tests; it returns the undo.
func SetExeForTest(path string) func() {
	old := exe
	exe = func() string { return path }
	return func() { exe = old }
}
