#ifndef BP_SEAT_POINTER_H
#define BP_SEAT_POINTER_H
#include "native.h"
struct bp_seat_pointer;
struct bp_seat_pointer *bp_pointer_open(int width, int height);
void bp_pointer_close(struct bp_seat_pointer *p);
int bp_pointer_read(struct bp_seat_pointer *p, bp_input_event *out, int max);
#endif
