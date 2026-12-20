/*
 * Copyright (C) 2026 shenmo <shenmo@spark-app.store>
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 *
 * dde-wayland-active-window - print the app_id of each active fullscreen
 * toplevel on Wayland.
 *
 * Usage:
 *   dde-wayland-active-window        print app_id of active fullscreen toplevels
 *   dde-wayland-active-window --all  print app_id and state bits of all toplevels
 *
 * The states are the bit positions from zwlr_foreign_toplevel_handle_v1.state:
 * bit 0 maximized, bit 1 minimized, bit 2 activated, bit 3 fullscreen.
 */

#define _POSIX_C_SOURCE 200809L

#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <wayland-client.h>

#include "wlr-foreign-toplevel-management-unstable-v1-client-protocol.h"

struct toplevel {
    struct toplevel *next;
    struct zwlr_foreign_toplevel_handle_v1 *handle;
    char *app_id;
    uint32_t states;
    bool closed;
};

static struct zwlr_foreign_toplevel_manager_v1 *toplevel_manager;
static struct toplevel *toplevels;

static void handle_title(void *data, struct zwlr_foreign_toplevel_handle_v1 *handle,
                         const char *title)
{
    (void)data;
    (void)handle;
    (void)title;
}

static void handle_app_id(void *data, struct zwlr_foreign_toplevel_handle_v1 *handle,
                          const char *app_id)
{
    (void)handle;
    struct toplevel *toplevel = data;
    free(toplevel->app_id);
    toplevel->app_id = app_id != NULL ? strdup(app_id) : NULL;
}

static void handle_output_enter(void *data,
                                struct zwlr_foreign_toplevel_handle_v1 *handle,
                                struct wl_output *output)
{
    (void)data;
    (void)handle;
    (void)output;
}

static void handle_output_leave(void *data,
                                struct zwlr_foreign_toplevel_handle_v1 *handle,
                                struct wl_output *output)
{
    (void)data;
    (void)handle;
    (void)output;
}

static void handle_state(void *data, struct zwlr_foreign_toplevel_handle_v1 *handle,
                         struct wl_array *state)
{
    (void)handle;
    struct toplevel *toplevel = data;
    uint32_t *values = state->data;
    size_t count = state->size / sizeof(uint32_t);

    toplevel->states = 0;
    for (size_t i = 0; i < count; i++) {
        if (values[i] < 32) {
            toplevel->states |= 1u << values[i];
        }
    }
}

static void handle_done(void *data, struct zwlr_foreign_toplevel_handle_v1 *handle)
{
    (void)data;
    (void)handle;
}

static void handle_closed(void *data, struct zwlr_foreign_toplevel_handle_v1 *handle)
{
    (void)handle;
    ((struct toplevel *)data)->closed = true;
}

static void handle_parent(void *data, struct zwlr_foreign_toplevel_handle_v1 *handle,
                          struct zwlr_foreign_toplevel_handle_v1 *parent)
{
    (void)data;
    (void)handle;
    (void)parent;
}

static const struct zwlr_foreign_toplevel_handle_v1_listener toplevel_listener = {
    .title = handle_title,
    .app_id = handle_app_id,
    .output_enter = handle_output_enter,
    .output_leave = handle_output_leave,
    .state = handle_state,
    .done = handle_done,
    .closed = handle_closed,
    .parent = handle_parent,
};

static void manager_toplevel(void *data, struct zwlr_foreign_toplevel_manager_v1 *manager,
                             struct zwlr_foreign_toplevel_handle_v1 *handle)
{
    (void)data;
    (void)manager;

    struct toplevel *toplevel = calloc(1, sizeof(*toplevel));
    if (toplevel == NULL) {
        return;
    }

    toplevel->handle = handle;
    toplevel->next = toplevels;
    toplevels = toplevel;
    zwlr_foreign_toplevel_handle_v1_add_listener(handle, &toplevel_listener, toplevel);
}

static void manager_finished(void *data, struct zwlr_foreign_toplevel_manager_v1 *manager)
{
    (void)data;
    (void)manager;
    toplevel_manager = NULL;
}

static const struct zwlr_foreign_toplevel_manager_v1_listener manager_listener = {
    .toplevel = manager_toplevel,
    .finished = manager_finished,
};

static void registry_global(void *data, struct wl_registry *registry, uint32_t name,
                            const char *interface, uint32_t version)
{
    (void)data;

    if (strcmp(interface, zwlr_foreign_toplevel_manager_v1_interface.name) == 0 &&
        toplevel_manager == NULL) {
        toplevel_manager = wl_registry_bind(
            registry, name, &zwlr_foreign_toplevel_manager_v1_interface,
            version < 3 ? version : 3);
        zwlr_foreign_toplevel_manager_v1_add_listener(toplevel_manager,
                                                      &manager_listener, NULL);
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

int main(int argc, char **argv)
{
    bool all = false;

    if (argc > 2 || (argc == 2 && strcmp(argv[1], "--all") != 0)) {
        fprintf(stderr, "usage: %s [--all]\n", argv[0]);
        return 2;
    }
    if (argc == 2) {
        all = true;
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
    if (toplevel_manager == NULL) {
        fprintf(stderr, "compositor does not provide wlr-foreign-toplevel-management\n");
        wl_display_disconnect(display);
        return 3;
    }

    /* Give the compositor a few round trips to deliver every initial
     * toplevel's title, app_id and state events. */
    for (int i = 0; i < 3; i++) {
        if (wl_display_roundtrip(display) < 0) {
            fprintf(stderr, "failed to read toplevel state\n");
            wl_display_disconnect(display);
            return 2;
        }
    }

    for (struct toplevel *toplevel = toplevels; toplevel != NULL;
         toplevel = toplevel->next) {
        if (toplevel->closed) {
            continue;
        }

        if (all) {
            printf("%s\t%u\n",
                   toplevel->app_id != NULL ? toplevel->app_id : "",
                   (unsigned)toplevel->states);
            continue;
        }

        const bool activated = (toplevel->states & (1u << 2)) != 0;
        const bool fullscreen = (toplevel->states & (1u << 3)) != 0;
        if (activated && fullscreen && toplevel->app_id != NULL &&
            toplevel->app_id[0] != '\0') {
            printf("%s\n", toplevel->app_id);
        }
    }

    wl_display_disconnect(display);
    return 0;
}
