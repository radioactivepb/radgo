// What libva-drm asks libdrm for, so that any device will do for a card.
#include <stdlib.h>

int drmGetNodeTypeFromFd(int fd) { return 2; } // DRM_NODE_RENDER
int drmGetMagic(int fd, unsigned *magic) { return -1; }
int drmAuthMagic(int fd, unsigned magic) { return -1; }
void *drmGetVersion(int fd) { return NULL; }
void drmFreeVersion(void *v) {}
