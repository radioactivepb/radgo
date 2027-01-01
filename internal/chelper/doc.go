// Package chelper makes C calls in a process of its own.
//
// Graphics drivers are C libraries. A static Go program can't load them,
// so chelper starts a small helper program with the system's dynamic
// loader, and the libraries are loaded there. The program is not a file
// that anyone has to ship: Start writes it into memory, 12 KiB on amd64.
// It holds about 100 machine instructions and no Go. All it does is wait
// for the address of a [Batch] in shared memory, make the C calls listed
// there, and answer.
//
// The memory is mapped at the same address on both sides, so C structs can
// hold pointers into it as they are.
//
// # Trust
//
// The helper protects the app from a driver that crashes, hangs or runs
// wild, not from a hostile one: it runs as the app's user, with all that
// user's rights. The shared memory is not closed to that user's other
// processes either, which can open it through /proc/<app>/fd and write into
// it, as into any wl_shm buffer. Both are accepted.
//
// When the helper ends or doesn't answer in time, [Batch.Run] returns an
// error and the [Process] is of no more use. What the helper writes into
// the memory is data: a [Ptr] can only be made here, never from a number
// that a C function returned, and a count that came back needs a check
// before it is used.
//
// The helper gets the memory and two sockets by inheritance. None of them
// has a name. Its other descriptors are closed before the first C call, it
// sees only the environment variables that drivers and the Vulkan loader
// read, and it ends when the app does.
//
// It needs Linux on amd64 or arm64, and a dynamically linked /bin/sh to
// learn which loader the system uses. The package is empty elsewhere.
package chelper
