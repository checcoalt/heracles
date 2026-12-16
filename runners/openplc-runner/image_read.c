/* Native read of one located cell of the OpenPLC image table: the runtime's
 * image lock is taken and released inside one C call, never across Python code. */
#include <stddef.h>
#include <stdint.h>
#include <string.h>

/* image_lock_fn is the runtime's image lock or unlock callback. */
typedef void (*image_lock_fn)(void);

int heracles_image_read(image_lock_fn lock, image_lock_fn unlock,
                        const void *const *table, size_t count, size_t index,
                        unsigned width, uint64_t *result);

/* copy_cell widens the width-byte value at cell into *result; width is 1, 2, 4 or 8. */
static void copy_cell(const void *cell, unsigned width, uint64_t *result)
{
    switch (width) {
    case 1: { uint8_t v; memcpy(&v, cell, sizeof v); *result = v; break; }
    case 2: { uint16_t v; memcpy(&v, cell, sizeof v); *result = v; break; }
    case 4: { uint32_t v; memcpy(&v, cell, sizeof v); *result = v; break; }
    default: { uint64_t v; memcpy(&v, cell, sizeof v); *result = v; break; }
    }
}

/* heracles_image_read copies the width-byte cell table[index] into *result,
 * holding the image lock for the pointer lookup and the copy. table holds
 * count cell pointers, NULL for an unmapped cell. Returns 0 on success; -1 on
 * an invalid argument (the lock is not taken) or an unmapped cell (the lock is
 * released and *result is left unchanged). */
int heracles_image_read(image_lock_fn lock, image_lock_fn unlock,
                        const void *const *table, size_t count, size_t index,
                        unsigned width, uint64_t *result)
{
    if (!lock || !unlock || !table || !result || index >= count ||
        (width != 1 && width != 2 && width != 4 && width != 8))
        return -1;

    /* Look up and copy the cell under the lock, unlocking on both outcomes. */
    int rc = -1;
    lock();
    const void *cell = table[index];
    if (cell) {
        copy_cell(cell, width, result);
        rc = 0;
    }
    unlock();
    return rc;
}
