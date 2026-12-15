Licence texts for the container image
=====================================

The TrailSource image adds the statically linked trailsource binary, a user
and three directories to alpine:3.24. The Alpine packages of the base image
and their licences are listed in NOTICE (from the image's package database,
/lib/apk/db/installed). This directory holds the full texts of those
licences that the Go modules' licence files (one directory up) do not
already contain:

  GPL-2.0-only.txt   alpine-baselayout, alpine-baselayout-data, apk-tools,
                     busybox, busybox-binsh, libapk, scanelf, ssl_client;
                     musl-utils (GPL-2.0-or-later part)
  MPL-2.0.txt        ca-certificates-bundle
  Apache-2.0.txt     libcrypto3, libssl3 (OpenSSL)
  Zlib.txt           zlib

MIT and BSD-2-Clause (alpine-keys, alpine-release, musl, musl-utils) are
permissive licences whose text carries each package's own copyright line;
those lines, and the corresponding source code of the GPL-licensed packages,
are in Alpine's aports repository and source mirrors:
https://gitlab.alpinelinux.org/alpine/aports (branch 3.24-stable).
