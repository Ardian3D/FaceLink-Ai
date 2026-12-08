package enrollmentsecure

// PreparePrivateDirectory applies the same Windows owner-only/no-reparse policy
// as encrypted storage. It never generates keys or touches an existing DB.
func PreparePrivateDirectory(path string) error { _, err := privateRoot(path, true); return err }
