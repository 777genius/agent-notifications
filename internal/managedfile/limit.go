// Package managedfile owns the size contract every installer path shares.
package managedfile

// MaxBytes bounds one managed file. It is a hard cap against unbounded reads,
// not a target size: release executables must stay well below it, otherwise the
// installer refuses its own official binary. It matches the per-file limit of
// the portable package installer, so both install paths accept the same bytes.
const MaxBytes = 64 << 20
