/* The C side of extern_function_values.elisa. Compile with `-Oz` for x86, where the functions
   are packed without padding and some start at an odd address. */
#include <stdint.h>

struct ramp { int64_t steps[9]; };

int c_add_one(int value) { return value + 1; }
int c_add_many(int value) { return value + 100000; }
int64_t c_triple(int64_t value) { return value * 3; }
double c_add_floats(double left, double right) { return left + right; }

int64_t c_weigh(int64_t a, int64_t b, int64_t c, int64_t d, int64_t e, int64_t f, int64_t g, int64_t h) {
  return a + 2 * b + 3 * c + 4 * d + 5 * e + 6 * f + 7 * g + 8 * h;
}

struct ramp c_ramp(int64_t start) {
  struct ramp result;
  for (int i = 0; i < 9; i++) result.steps[i] = start + i;
  return result;
}

/* How many of the functions start at an odd address. The volatile copies keep the compiler
   from assuming the answer. */
int c_odd_addresses(void) {
  volatile uintptr_t addresses[] = {(uintptr_t)c_add_one, (uintptr_t)c_add_many, (uintptr_t)c_triple,
                                    (uintptr_t)c_add_floats, (uintptr_t)c_weigh, (uintptr_t)c_ramp};
  int odd = 0;
  for (int i = 0; i < 6; i++) odd += (int)(addresses[i] & 1);
  return odd;
}
