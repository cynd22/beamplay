package present

/*
#include <errno.h>
#include <stdint.h>
#include <time.h>

static void wait_until_monotonic(int64_t ns) {
	struct timespec deadline = { .tv_sec = ns / 1000000000, .tv_nsec = ns % 1000000000 };
	while (clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &deadline, NULL) == EINTR) {}
}
*/
import "C"

// WaitUntilMonotonic waits for a presentation-clock deadline. Call it before
// entering Submit, outside the native GPU-object lock.
func WaitUntilMonotonic(ns int64) {
	C.wait_until_monotonic(C.int64_t(ns))
}
