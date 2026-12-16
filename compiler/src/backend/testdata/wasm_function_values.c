/* The C side of wasm_function_values.elisa, with the allocator its closures need. A test moves
   HEAP_START above 2 GiB to check that a closure's whole address survives its mark. */
#include <stddef.h>
#include <stdint.h>

#ifndef HEAP_START
#define HEAP_START 0x100000u
#endif

typedef int (*action)(int);

int c_add_one(int value) { return value + 1; }
int c_add_many(int value) { return value + 100000; }
int c_triple(int value) { return value * 3; }

action c_choose(int which) { return which == 0 ? c_add_one : c_add_many; }
int c_table_index(action value) { return (int)(uintptr_t)value; }

void *malloc(size_t size) {
  static uintptr_t next = HEAP_START;
  uintptr_t start = next;
  next += (size + 15) & ~(uintptr_t)15;
  return (void *)start;
}
void free(void *block) { (void)block; }
void arena_free(void *arena) { (void)arena; }
