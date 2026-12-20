/*
 * Copyright (C) 2026 shenmo <shenmo@spark-app.store>
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 *
 * dde-wayland-idle - report seat idle state on Wayland.
 *
 * Usage: dde-wayland-idle <timeout-ms>
 *
 * Prints "IDLE" when the seat has been idle for the given timeout and
 * "RESUMED" when user input is seen again. The compositor's idle inhibitors
 * are honored because get_idle_notification() is used instead of
 * get_input_idle_notification().
 */

#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <wayland-client.h>

#include "ext-idle-notify-v1-client-protocol.h"

struct wl_seat *seat;
struct ext_idle_notifier_v1 *idle_notifier;

static void registry_global(void *data, struct wl_registry *registry,
                            uint32_t name, const char *interface,
                            uint32_t version)
{
    (void)data;

    if (strcmp(interface, wl_seat_interface.name) == 0) {
        if (seat == NULL) {
            seat = wl_registry_bind(registry, name, &wl_seat_interface,
                                    version < 5 ? version : 5);
        }
    } else if (strcmp(interface, ext_idle_notifier_v1_interface.name) == 0) {
        if (idle_notifier == NULL) {
            idle_notifier = wl_registry_bind(
                registry, name, &ext_idle_notifier_v1_interface, 1);
        }
    }
}

static void registry_global_remove(void *data, struct wl_registry *registry,
                                   uint32_t name)
{
    (void)data;
    (void)registry;
    (void)name;
}

static const struct wl_registry_listener registry_listener = {
    .global = registry_global,
    .global_remove = registry_global_remove,
};

static void notification_idled(void *data,
                               struct ext_idle_notification_v1 *notification)
{
    (void)data;
    (void)notification;
    fputs("IDLE\n", stdout);
    fflush(stdout);
}

static void notification_resumed(void *data,
                                 struct ext_idle_notification_v1 *notification)
{
    (void)data;
    (void)notification;
    fputs("RESUMED\n", stdout);
    fflush(stdout);
}

static const struct ext_idle_notification_v1_listener notification_listener = {
    .idled = notification_idled,
    .resumed = notification_resumed,
};

int main(int argc, char **argv)
{
    unsigned long timeout;
    char *end = NULL;

    if (argc != 2) {
        fprintf(stderr, "usage: %s <timeout-ms>\n", argv[0]);
        return 2;
    }

    errno = 0;
    timeout = strtoul(argv[1], &end, 10);
    if (errno != 0 || end == argv[1] || *end != '\0' || timeout == 0 ||
        timeout > UINT32_MAX) {
        fprintf(stderr, "invalid timeout: %s\n", argv[1]);
        return 2;
    }

    struct wl_display *display = wl_display_connect(NULL);
    if (display == NULL) {
        fprintf(stderr, "failed to connect to the Wayland display\n");
        return 2;
    }

    struct wl_registry *registry = wl_display_get_registry(display);
    wl_registry_add_listener(registry, &registry_listener, NULL);
    if (wl_display_roundtrip(display) < 0) {
        fprintf(stderr, "failed to read the Wayland registry\n");
        wl_display_disconnect(display);
        return 2;
    }

    if (idle_notifier == NULL) {
        fprintf(stderr, "compositor does not provide ext-idle-notify-v1\n");
        wl_display_disconnect(display);
        return 3;
    }
    if (seat == NULL) {
        fprintf(stderr, "no wl_seat available\n");
        wl_display_disconnect(display);
        return 3;
    }

    struct ext_idle_notification_v1 *notification =
        ext_idle_notifier_v1_get_idle_notification(idle_notifier,
                                                   (uint32_t)timeout, seat);
    ext_idle_notification_v1_add_listener(notification, &notification_listener,
                                          NULL);
    if (wl_display_roundtrip(display) < 0) {
        fprintf(stderr, "failed to request an idle notification\n");
        wl_display_disconnect(display);
        return 2;
    }

    while (wl_display_dispatch(display) >= 0) {
    }

    if (wl_display_get_error(display) != 0) {
        fprintf(stderr, "Wayland display error: %s\n",
                strerror(wl_display_get_error(display)));
    }

    wl_display_disconnect(display);
    return 0;
}
