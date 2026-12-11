#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

typedef uint32_t (*cb_u32)(uint32_t);
typedef uint32_t (*cb_context)(const uint8_t *, uint32_t);

typedef struct { uint8_t a; uint16_t b; uint32_t c; } Small;
typedef struct { uint8_t a, b, c; } Odd;
typedef struct { uint64_t a; uint8_t b; } Mid;
typedef struct { float f; int32_t i; } Mixed;
typedef struct { float x, y, z; } Floats;
typedef struct { double v[2]; double w, u; } Doubles;
typedef struct { uint64_t a, b; uint32_t c; uint8_t d[5]; } Big;
typedef struct { Small s; int8_t t; cb_u32 cb; int16_t arr[3]; } Nested;

extern Small p_small(Small, uint32_t);
extern Odd p_odd(Odd);
extern Mid p_mid(Mid, Mid);
extern Mixed p_mixed(Mixed);
extern Floats p_floats(Floats);
extern Doubles p_doubles(Doubles);
extern Big p_big(Big, uint64_t);
extern Nested p_nested(Nested);
extern Big p_many(Mid, Mid, Mid, Mid, Small, Doubles, Doubles, Floats, Big, Odd);
extern Floats p_many_floats(Mid, Mid, Mid, Mid, Small, Doubles, Doubles, Floats, Big, Odd);
extern Big p_via_c_big(uint32_t);
extern uint64_t p_via_c_take(Small, Odd, Mid, Mixed, Floats, Doubles, Big);
extern Floats p_via_c_floats(Floats);
extern Mid p_via_c_mid(Mid);
extern Odd p_via_c_odd(Odd);
extern uint64_t p_big_by_pointer(Big);
extern uint64_t p_forward_pointer(const Big *);
extern const Big *p_identity_pointer(const Big *);
extern uint32_t p_apply(cb_u32, uint32_t);
extern Big p_apply_structs(Big (*)(Small, Floats, Big), Small, Floats, Big);
extern uint32_t p_apply_field(Nested, uint32_t);
extern cb_u32 p_identity_callback(cb_u32);
extern uint32_t p_twice(uint32_t);
extern uint32_t p_invoke_in_c(cb_u32, uint32_t);
extern uint32_t p_invoke_nested_in_c(cb_u32, uint32_t);
extern uint32_t p_add_context(const uint8_t *, uint32_t);
extern uint32_t p_invoke_context(cb_context, const uint8_t *, uint32_t);
extern uint32_t p_pert_indirect(uint8_t);
extern size_t p_layout(uint32_t);

static int failures;

#define CHECK(cond)                                                     \
    do {                                                                \
        if (!(cond)) {                                                  \
            fprintf(stderr, "%s:%d: %s\n", __FILE__, __LINE__, #cond);  \
            failures++;                                                 \
        }                                                               \
    } while (0)

/* The C side of the Pert extern declarations. */
Big c_make_big(uint32_t seed) {
    Big b = {seed, (uint64_t)seed << 32, seed + 1, {1, 2, 3, 4, (uint8_t)seed}};
    return b;
}
uint64_t c_take(Small s, Odd o, Mid m, Mixed x, Floats f, Doubles d, Big b) {
    uint64_t sum = s.a + s.b + s.c + o.a + o.b + o.c + m.a + m.b + (uint64_t)x.i + b.a + b.b + b.c + b.d[4];
    if (x.f != 0.5f || f.x != 1.5f || f.y != 2.5f || f.z != 3.5f || d.v[0] != 4.25 || d.v[1] != 5.25 ||
        d.w != 6.25 || d.u != 7.25) {
        return 0;
    }
    return sum;
}
Floats c_floats(Floats f) { return (Floats){f.x * 2, f.y * 2, f.z * 2}; }
Mid c_mid(Mid m) { return (Mid){m.a + 1, (uint8_t)(m.b + 1)}; }
Odd c_odd(Odd o) { return (Odd){o.b, o.c, o.a}; }
uint64_t c_read_big(const Big *p) { return p->a + p->b + p->c + p->d[0] + p->d[4]; }
uint32_t c_invoke(cb_u32 cb, uint32_t x) { return cb(x) + 100; }
uint32_t c_invoke_context(cb_context cb, const uint8_t *context, uint32_t x) {
    return cb(context, x) + 100;
}
uint32_t c_invoke_nested(Nested n, uint32_t x) {
    if (n.s.a != 1 || n.s.b != 2 || n.s.c != 3 || n.t != -4 || n.arr[0] != 5 || n.arr[1] != 6 || n.arr[2] != 7) {
        return 0;
    }
    return n.cb(x) + 1000;
}

static uint32_t add_seven(uint32_t x) { return x + 7; }
static Big combine(Small s, Floats f, Big b) {
    Big r = b;
    r.a = s.a + s.b + s.c;
    r.c = (uint32_t)(f.x + f.y + f.z);
    return r;
}

static void layout(void) {
    size_t want[] = {
        sizeof(Small), _Alignof(Small), offsetof(Small, b), offsetof(Small, c),
        sizeof(Odd), _Alignof(Odd), offsetof(Odd, c),
        sizeof(Mid), _Alignof(Mid), offsetof(Mid, b),
        sizeof(Mixed), _Alignof(Mixed), offsetof(Mixed, i),
        sizeof(Floats), _Alignof(Floats), offsetof(Floats, z),
        sizeof(Doubles), _Alignof(Doubles), offsetof(Doubles, u),
        sizeof(Big), _Alignof(Big), offsetof(Big, c), offsetof(Big, d),
        sizeof(Nested), _Alignof(Nested), offsetof(Nested, t), offsetof(Nested, cb), offsetof(Nested, arr),
        sizeof(cb_u32), _Alignof(cb_u32),
        sizeof(Small[3]), _Alignof(int8_t), sizeof(size_t), sizeof(double), _Alignof(uint16_t),
    };
    for (uint32_t i = 0; i < sizeof want / sizeof want[0]; i++) {
        if (p_layout(i) != want[i]) {
            fprintf(stderr, "layout %u: pert %zu, C %zu\n", i, p_layout(i), want[i]);
            failures++;
        }
    }
    CHECK(p_layout(sizeof want / sizeof want[0]) == 0xffff);
}

int main(void) {
    layout();

    /* Pert exports take and return structs by value. */
    Small s = p_small((Small){10, 20, 30}, 5);
    CHECK(s.a == 11 && s.b == 22 && s.c == 35);
    Odd o = p_odd((Odd){1, 2, 3});
    CHECK(o.a == 3 && o.b == 1 && o.c == 2);
    Mid m = p_mid((Mid){1ull << 40, 0xf0}, (Mid){5, 0x0f});
    CHECK(m.a == (1ull << 40) + 5 && m.b == 0xff);
    Mixed x = p_mixed((Mixed){0.25f, -7});
    CHECK(x.f == 0.25f && x.i == -8);
    Floats f = p_floats((Floats){1, 2, 3});
    CHECK(f.x == 3 && f.y == 1 && f.z == 2);
    Doubles d = p_doubles((Doubles){{1, 2}, 3, 4});
    CHECK(d.v[0] == 1 && d.v[1] == 2 && d.w == 4 && d.u == 3);
    Big b = p_big((Big){1, 2, 3, {4, 5, 6, 7, 8}}, 10);
    CHECK(b.a == 2 && b.b == 11 && b.c == 3 && memcmp(b.d, (uint8_t[]){4, 5, 6, 7, 8}, 5) == 0);
    Nested n = p_nested((Nested){{1, 2, 3}, -9, add_seven, {-1, 0, 1}});
    CHECK(n.s.a == 2 && n.s.b == 4 && n.s.c == 4 && n.t == -9 && n.cb == add_seven);
    CHECK(n.arr[0] == -1 && n.arr[1] == 0 && n.arr[2] == 1);

    /* Arguments past the registers go on the stack. */
    Mid m1 = {1, 9}, m2 = {2, 9}, m3 = {3, 9}, m4 = {4, 44};
    Small s1 = {0, 0, 1000};
    Doubles d1 = {{1, 2}, 3, 4}, d2 = {{5, 6}, 7, 8};
    Floats f1 = {9.5f, 10.5f, 11.5f};
    Big b1 = {20000, 0, 0, {9, 8, 7, 6, 5}};
    Odd o1 = {0, 0, 77};
    Big many = p_many(m1, m2, m3, m4, s1, d1, d2, f1, b1, o1);
    CHECK(many.a == 1 + 2 + 3 + 4 + 1000 + 20000 && many.b == 77 && many.c == 44);
    CHECK(memcmp(many.d, b1.d, 5) == 0);
    Floats mf = p_many_floats(m1, m2, m3, m4, s1, d1, d2, f1, b1, o1);
    CHECK(mf.x == 9.5f && mf.y == 10.5f && mf.z == 11.5f);

    /* Pert calls C with structs by value. */
    Big made = p_via_c_big(0x12345678);
    CHECK(made.a == 0x12345678 && made.b == 0x1234567800000000ull && made.c == 0x12345679 && made.d[4] == 0x78);
    uint64_t took = p_via_c_take((Small){1, 2, 3}, (Odd){4, 5, 6}, (Mid){7, 8}, (Mixed){0.5f, 9},
                                 (Floats){1.5f, 2.5f, 3.5f}, (Doubles){{4.25, 5.25}, 6.25, 7.25},
                                 (Big){10, 11, 12, {0, 0, 0, 0, 13}});
    CHECK(took == 1 + 2 + 3 + 4 + 5 + 6 + 7 + 8 + 9 + 10 + 11 + 12 + 13);
    Floats cf = p_via_c_floats((Floats){1, 2, 3});
    CHECK(cf.x == 2 && cf.y == 4 && cf.z == 6);
    Mid cm = p_via_c_mid((Mid){41, 254});
    CHECK(cm.a == 42 && cm.b == 255);
    Odd co = p_via_c_odd((Odd){1, 2, 3});
    CHECK(co.a == 2 && co.b == 3 && co.c == 1);

    /* Structs by pointer. */
    Big pb = {100, 200, 300, {1, 0, 0, 0, 4}};
    CHECK(p_big_by_pointer(pb) == 605);
    CHECK(p_forward_pointer(&pb) == 605);
    CHECK(p_identity_pointer(&pb) == &pb);

    /* Callbacks called from Pert: a C function and a Pert export. */
    CHECK(p_apply(add_seven, 1) == 9);
    CHECK(p_apply(p_twice, 21) == 43);
    Big cs = p_apply_structs(combine, (Small){1, 2, 3}, (Floats){1, 2, 3}, (Big){7, 8, 9, {1, 2, 3, 4, 5}});
    CHECK(cs.a == 6 && cs.b == 8 && cs.c == 6 && memcmp(cs.d, (uint8_t[]){1, 2, 3, 4, 5}, 5) == 0);
    CHECK(p_apply_field((Nested){{0, 0, 0}, 0, add_seven, {0, 0, 0}}, 5) == 12);
    CHECK(p_identity_callback(add_seven) == add_seven);

    /* Callbacks handed by Pert to C, which calls them. */
    CHECK(p_invoke_in_c(add_seven, 1) == 108);
    CHECK(p_invoke_in_c(p_twice, 4) == 108);
    CHECK(p_invoke_nested_in_c(p_twice, 5) == 1010);
    /* The context remains live on this thread for the synchronous call. */
    const uint8_t context = 7;
    CHECK(p_invoke_context(p_add_context, &context, 5) == 112);

    /* A Pert call evaluates its callee before an argument replaces it. */
    CHECK(p_pert_indirect(1) == 44);
    CHECK(p_pert_indirect(0) == 35);

    if (failures != 0) {
        fprintf(stderr, "%d failures\n", failures);
        return 1;
    }
    return 0;
}
