//go:build riscv64 || loong64

package filesync

// These have only renameat2, which is renameat when its flags are 0.
const sysRenameat = 276
