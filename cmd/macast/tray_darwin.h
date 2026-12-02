#ifndef MACAST_TRAY_DARWIN_H
#define MACAST_TRAY_DARWIN_H

#include <stddef.h>

void macastTrayRun(const void *iconBytes, size_t iconLen, const char *menuJSON);
void macastTrayUpdate(const char *menuJSON);
void macastTrayAlert(const char *title, const char *message, const char *openURL);
void macastTrayStop(void);

#endif
