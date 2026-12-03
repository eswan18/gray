package signin

// FileLockerNotifying is FileLocker calling busy once when it finds the
// lock held, so that a test knows a second taker is waiting.
func FileLockerNotifying(busy func()) Locker { return fileLocker{busy: busy} }
