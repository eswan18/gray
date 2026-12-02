package store

// SetBeforeRename makes every private write call f after its temporary
// file is written and synced, before it is renamed into place. It returns
// a function that restores the default.
func SetBeforeRename(f func()) (restore func()) {
	old := beforeRename
	beforeRename = f
	return func() { beforeRename = old }
}

// SetFileStoreCheck replaces the check that this system can keep a file
// private.
func SetFileStoreCheck(f func() error) (restore func()) {
	old := fileStoreCheck
	fileStoreCheck = f
	return func() { fileStoreCheck = old }
}
