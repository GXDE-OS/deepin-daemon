/*
 * Copyright (C) 2026 shenmo <shenmo@spark-app.store>
 *
 * SPDX-License-Identifier: GPL-3.0-or-later
 *
 * dde-wayland-dpms - request DPMS on/off for all outputs through the
 * org_kde_kwin_dpms protocol.
 *
 * Usage: dde-wayland-dpms on|off
 */

#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <wayland-client.h>

#include "dpms-client-protocol.h"

struct output {
    struct wl_output *wl_output;
    struct org_kde_kwin_dpms *dpms;
    int supported;
};

static struct org_kde_kwin_dpms_manager *dpms_manager;
static struct output *outputs;
static size_t outputs_len;
static size_t outputs_cap;

static struct output *output_add(void)
{
    if (outputs_len == outputs_cap) {
        size_t cap = outputs_cap == 0 ? 4 : outputs_cap * 2;
        struct output *grown = realloc(outputs, cap * sizeof(*outputs));
        if (grown == NULL) {
            return NULL;
        }
        outputs = grown;
        outputs_cap = cap;
    }

    struct output *out = &outputs[outputs_len++];
    memset(out, 0, sizeof(*out));
    return out;
}

static void dpms_supported(void *data, struct org_kde_kwin_dpms *dpms,
                           uint32_t supported)
{
    (void)dpms;
    ((struct output *)data)->supported = supported != 0;
}

static void dpms_mode(void *data, struct org_kde_kwin_dpms *dpms,
                      uint32_t mode)
{
    (void)data;
    (void)dpms;
    (void)mode;
}

static void dpms_done(void *data, struct org_kde_kwin_dpms *dpms)
{
    (void)data;
    (void)dpms;
}

static const struct org_kde_kwin_dpms_listener dpms_listener = {
    .supported = dpms_supported,
    .mode = dpms_mode,
    .done = dpms_done,
};

static void registry_global(void *data, struct wl_registry *registry,
                            uint32_t name, const char *interface,
                            uint32_t version)
{
    (void)data;

    if (strcmp(interface, wl_output_interface.name) == 0) {
        struct output *out = output_add();
        if (out == NULL) {
            return;
        }
        out->wl_output = wl_registry_bind(
            registry, name, &wl_output_interface, version < 4 ? version : 4);
    } else if (strcmp(interface, org_kde_kwin_dpms_manager_interface.name) ==
               0) {
        if (dpms_manager == NULL) {
            dpms_manager = wl_registry_bind(
                registry, name, &org_kde_kwin_dpms_manager_interface, 1);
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

int main(int argc, char **argv)
{
    uint32_t target;

    if (argc != 2) {
        fprintf(stderr, "usage: %s on|off\n", argv[0]);
        return 2;
    }
    if (strcmp(argv[1], "on") == 0) {
        target = ORG_KDE_KWIN_DPMS_MODE_ON;
    } else if (strcmp(argv[1], "off") == 0) {
        target = ORG_KDE_KWIN_DPMS_MODE_OFF;
    } else {
        fprintf(stderr, "usage: %s on|off\n", argv[0]);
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

    if (dpms_manager == NULL) {
        fprintf(stderr, "compositor does not provide org_kde_kwin_dpms\n");
        wl_display_disconnect(display);
        return 3;
    }

    for (size_t i = 0; i < outputs_len; i++) {
        if (outputs[i].wl_output == NULL) {
            continue;
        }
        outputs[i].dpms =
            org_kde_kwin_dpms_manager_get(dpms_manager, outputs[i].wl_output);
        if (outputs[i].dpms != NULL) {
            org_kde_kwin_dpms_add_listener(outputs[i].dpms, &dpms_listener,
                                           &outputs[i]);
        }
    }

    if (wl_display_roundtrip(display) < 0) {
        fprintf(stderr, "failed to query DPMS support\n");
        wl_display_disconnect(display);
        return 2;
    }

    size_t requested = 0;
    for (size_t i = 0; i < outputs_len; i++) {
        if (outputs[i].dpms == NULL || !outputs[i].supported) {
            continue;
        }
        org_kde_kwin_dpms_set(outputs[i].dpms, target);
        requested++;
    }

    if (requested == 0) {
        fprintf(stderr, "no output supports DPMS\n");
        wl_display_disconnect(display);
        return 1;
    }

    if (wl_display_roundtrip(display) < 0) {
        fprintf(stderr, "failed to request DPMS %s\n", argv[1]);
        wl_display_disconnect(display);
        return 2;
    }

    wl_display_disconnect(display);
    return 0;
}
