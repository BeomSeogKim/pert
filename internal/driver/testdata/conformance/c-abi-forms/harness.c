#include <stdint.h>
#include <stdio.h>

typedef struct { float a, b, c, d; } Quad;
typedef struct { float a, b, c, d, e; } Five;
typedef struct { float a; double b; } MixF;
typedef struct { uint8_t a; } One;
typedef struct { uint32_t a, b; } Pair;
typedef struct { Pair p[2]; uint8_t tag; } Wrap;
typedef uint32_t (*cb_u32)(uint32_t);
typedef Five (*cb_struct)(Pair, Quad);

extern int32_t p_small_ints(uint8_t, int8_t, uint16_t, int16_t);
extern int8_t p_neg8(int8_t);
extern uint16_t p_inc16(uint16_t);
extern intptr_t p_sizes(size_t, intptr_t);
extern Quad p_quad(Quad);
extern Five p_five(Five);
extern MixF p_mixf(MixF);
extern One p_one(One);
extern Wrap p_wrap(Wrap);
extern int16_t p_via_small_ints(uint8_t, int8_t, uint16_t, int16_t);
extern int8_t p_via_neg8(int8_t);
extern size_t p_via_sizes(size_t, intptr_t);
extern MixF p_via_quad(Quad, MixF);
extern Five p_via_five(Five);
extern One p_via_one(One);
extern Wrap p_via_wrap(Wrap);
extern uint32_t p_via_callback(uint32_t);
extern Five p_via_struct_callback(cb_struct, Pair);

static int failures;

#define CHECK(cond)                                                     \
    do {                                                                \
        if (!(cond)) {                                                  \
            fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #cond);  \
            failures++;                                                 \
        }                                                               \
    } while (0)

/* The C side of the Pert extern declarations. */
int16_t c_small_ints(uint8_t a, int8_t b, uint16_t c, int16_t d) { return (int16_t)(a + b + (c >> 8) - d); }
int8_t c_neg8(int8_t x) { return (int8_t)(-x - 1); }
size_t c_sizes(size_t a, intptr_t b) { return a + (size_t)(b * 2); }
MixF c_quad(Quad q, MixF m) { return (MixF){q.a + q.b + q.c + q.d + m.a, m.b * 2}; }
Five c_five(Five f) { return (Five){f.b, f.c, f.d, f.e, f.a}; }
One c_one(One o) { return (One){(uint8_t)(o.a + 1)}; }
Wrap c_wrap(Wrap w) { return (Wrap){{w.p[1], w.p[0]}, (uint8_t)(w.tag * 2)}; }
static uint32_t triple(uint32_t x) { return x * 3; }
cb_u32 c_callback(void) { return triple; }
Five c_struct_callback(cb_struct cb, Pair p) { Quad q = {1.5f, 2.5f, 3.5f, 4.5f}; return cb(p, q); }
static Five make_five(Pair p, Quad q) { return (Five){(float)p.a, (float)p.b, q.a + q.b, q.c, q.d}; }

int main(void) {
    /* C calls Pert. */
    CHECK(p_small_ints(255, -128, 65535, -32768) == 255 * 1000000 - 128 * 10000 + 65535 + 32768);
    CHECK(p_neg8(-128) == -128 && p_neg8(5) == -5);
    CHECK(p_inc16(65535) == 0 && p_inc16(7) == 8);
    CHECK(p_sizes((size_t)1 << 40 | 9, -5) == 3);
    Quad q = p_quad((Quad){1, 2, 3, 4});
    CHECK(q.a == 4 && q.b == 3 && q.c == 2 && q.d == 1);
    Five f = p_five((Five){1, 2, 3, 4, 5});
    CHECK(f.a == 5 && f.b == 4 && f.c == 3 && f.d == 2 && f.e == 1.5f);
    MixF m = p_mixf((MixF){1.5f, 2.0});
    CHECK(m.a == 3.0f && m.b == 2.25);
    CHECK(p_one((One){0x0f}).a == 0xf0);
    Wrap w = p_wrap((Wrap){{{1, 2}, {3, 4}}, 9});
    CHECK(w.p[0].a == 4 && w.p[0].b == 3 && w.p[1].a == 2 && w.p[1].b == 1 && w.tag == 10);

    /* Pert calls C. */
    CHECK(p_via_small_ints(200, -100, 0x1234, -7) == (int16_t)(200 - 100 + 0x12 + 7));
    CHECK(p_via_neg8(-128) == 127 && p_via_neg8(3) == -4);
    CHECK(p_via_sizes((size_t)1 << 40, -3) == ((size_t)1 << 40) - 6);
    MixF mq = p_via_quad((Quad){1, 2, 3, 4}, (MixF){0.5f, 4.0});
    CHECK(mq.a == 10.5f && mq.b == 8.0);
    Five f2 = p_via_five((Five){1, 2, 3, 4, 5});
    CHECK(f2.a == 2 && f2.b == 3 && f2.c == 4 && f2.d == 5 && f2.e == 1);
    CHECK(p_via_one((One){254}).a == 255);
    Wrap w2 = p_via_wrap((Wrap){{{1, 2}, {3, 4}}, 21});
    CHECK(w2.p[0].a == 3 && w2.p[0].b == 4 && w2.p[1].a == 1 && w2.p[1].b == 2 && w2.tag == 42);
    CHECK(p_via_callback(5) == 16);
    Five f3 = p_via_struct_callback(make_five, (Pair){7, 8});
    CHECK(f3.a == 7 && f3.b == 8 && f3.c == 4.0f && f3.d == 3.5f && f3.e == 4.5f);

    if (failures) {
        return 1;
    }
    printf("ok\n");
    return 0;
}
