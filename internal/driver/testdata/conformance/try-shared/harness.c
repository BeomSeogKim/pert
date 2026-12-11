#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

extern uint32_t t78_try(uint8_t);
extern uint8_t t78_shared(uint8_t);
extern uint16_t t78_packet(uint8_t);

void t78_observe(uint8_t event) {
    printf("effect %u\n", (unsigned)event);
    fflush(stdout);
}

int main(int argc, char **argv) {
    if (argc != 3) return 2;
    uint8_t input = (uint8_t)strtoul(argv[2], NULL, 10);
    if (!strcmp(argv[1], "try")) {
        uint32_t value = t78_try(input);
        printf("return u32 %u\n", (unsigned)value);
    } else if (!strcmp(argv[1], "shared")) {
        printf("return u8 %u\n", (unsigned)t78_shared(input));
    } else if (!strcmp(argv[1], "packet")) {
        printf("return u16 %u\n", (unsigned)t78_packet(input));
    } else {
        return 3;
    }
    return 0;
}
