package squashfs_test

import (
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/archive/squashfs"
)

func ExampleWriteDir() {
	f, err := os.Create("rootfs.squashfs")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if err := squashfs.WriteDir(f, "rootfs", &squashfs.Options{Compression: squashfs.Zstd}); err != nil {
		log.Fatal(err)
	}
}
