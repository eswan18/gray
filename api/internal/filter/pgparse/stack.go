package pgparse

/*
#cgo linux CFLAGS: -D_GNU_SOURCE
#include <pthread.h>
#include <stddef.h>
#include <sys/resource.h>
#include <unistd.h>
#if defined(__linux__)
#include <sys/syscall.h>
#endif

// The stack the threads the Go runtime creates should have, so that C code
// called on them has room. The Go runtime creates them with pthread_create
// and the default attributes, so raising the default here, in a constructor
// that runs before the runtime starts, covers all of them. musl, whose own
// default is 128 KB, caps a raised default at 8 MB. macOS has no such call;
// there the runtime gives each thread the main thread's stack, 8 MB.
#define PGPARSE_THREAD_STACK ((size_t)16 << 20)

#if defined(__linux__)
__attribute__((constructor)) static void pgparse_raise_thread_stack(void) {
	pthread_attr_t attr;
	size_t size = 0;
	if (pthread_attr_init(&attr) != 0) {
		return;
	}
	if (pthread_attr_getstacksize(&attr, &size) == 0 && size < PGPARSE_THREAD_STACK &&
		pthread_attr_setstacksize(&attr, PGPARSE_THREAD_STACK) == 0) {
		pthread_setattr_default_np(&attr);
	}
	pthread_attr_destroy(&attr);
}
#endif

// The size of the calling thread's stack, or -1 if it cannot be read.
static long long pgparse_thread_stack_size(void) {
#if defined(__APPLE__)
	return (long long)pthread_get_stacksize_np(pthread_self());
#elif defined(__linux__)
	pthread_attr_t attr;
	size_t size = 0;
	if (pthread_getattr_np(pthread_self(), &attr) != 0) {
		return -1;
	}
	int err = pthread_attr_getstacksize(&attr, &size);
	pthread_attr_destroy(&attr);
	return err == 0 ? (long long)size : -1;
#else
	return -1;
#endif
}

// The limit on the main thread's stack, which goroutines also run on: 0 if
// there is none, -1 if it cannot be read.
static long long pgparse_main_stack_limit(void) {
	struct rlimit rl;
	if (getrlimit(RLIMIT_STACK, &rl) != 0) {
		return -1;
	}
	return rl.rlim_cur == RLIM_INFINITY ? 0 : (long long)rl.rlim_cur;
}

static int pgparse_is_main_thread(void) {
#if defined(__APPLE__)
	return pthread_main_np();
#elif defined(__linux__)
	return syscall(SYS_gettid) == getpid();
#else
	return 0;
#endif
}
*/
import "C"

import (
	"fmt"
	"runtime"
)

// minThreadStack is the smallest C stack CheckStack accepts: 8 MB, the size
// at which the worst inputs MaxInputBytes and MaxDepth allow were measured
// to leave a wide margin, less 64 KB for the guard page and thread-local
// storage some platforms count against it (macOS reports 8 MB less 4 KB).
const minThreadStack = 8<<20 - 64<<10

// CheckStack returns an error, naming the size it found, if a thread the
// Go runtime creates has a C stack smaller than 8 MB (with the allowance
// minThreadStack describes), or if the main thread's stack is limited to
// less. It reads the thread's size on such a thread, not on the main one.
// The parser's C code has no guard against overflowing its stack, so the
// server calls this at start-up and refuses to run if it fails.
func CheckStack() error {
	var size int64
	onNonMainThread(func() { size = threadStackSize() })
	if err := checkStackSize("a thread's C stack", size); err != nil {
		return err
	}
	if limit := mainStackLimit(); limit != 0 {
		return checkStackSize("the main thread's stack limit", limit)
	}
	return nil
}

func checkStackSize(what string, size int64) error {
	if size < 0 {
		return fmt.Errorf("pgparse: cannot read %s", what)
	}
	if size < minThreadStack {
		return fmt.Errorf("pgparse: %s is %d bytes, under the %d the parser needs", what, size, minThreadStack)
	}
	return nil
}

func threadStackSize() int64 { return int64(C.pgparse_thread_stack_size()) }

func mainStackLimit() int64 { return int64(C.pgparse_main_stack_limit()) }

func isMainThread() bool { return C.pgparse_is_main_thread() != 0 }

// onNonMainThread runs f on a goroutine locked to an OS thread other than
// the process's main thread, whose stack is not one the Go runtime made.
func onNonMainThread(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if isMainThread() {
			// This goroutine now holds the main thread, so the next one
			// cannot be given it.
			onNonMainThread(f)
			return
		}
		f()
	}()
	<-done
}
