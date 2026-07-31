#ifndef TCPFORWARDER_TRAY_DARWIN_H
#define TCPFORWARDER_TRAY_DARWIN_H

int tray_create(void);
void tray_update(int running, int errors, int total);
void tray_destroy(void);

extern void trayGoShowWindow(void);
extern void trayGoStartAll(void);
extern void trayGoStopAll(void);
extern void trayGoQuit(void);

#endif
