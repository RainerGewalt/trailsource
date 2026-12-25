#!/usr/bin/env python3
"""Owner, permissions and times of what a release ships.

  check_artifact_metadata.py archive FILE...
  check_artifact_metadata.py image < ROOTFS.tar

archive: release archives as GoReleaser writes them (tar.gz, zip). Every
entry is a regular file with the permissions that .goreleaser.yaml sets
(0644, the program 0755) and is owned by root (tar), and all entries of an
archive carry one time. An archive then holds nothing of the machine that
built it. 0.1.5 took all three from the checkout: its files had mode 0600
and the user and the times of the build host.

image: the root file system of the image as a tar stream (docker export).
The program and everything below /usr/share/licenses/trailsource can be
read by every user, so also by the one the image runs as.

Exits 0 when all of it holds, 1 with a line per finding, 2 on wrong use.
"""
import stat
import sys
import tarfile
import zipfile

PROGRAMS = ("trailsource", "trailsource.exe")
IMAGE_PROGRAM = "usr/local/bin/trailsource"
IMAGE_LICENCES = "usr/share/licenses/trailsource"
IMAGE_DIRS = ("usr", "usr/share", "usr/share/licenses", "usr/local", "usr/local/bin")


def check_archive(path):
    """Findings for one archive, one line each."""
    found, times, names = [], set(), []

    def entry(name, regular, mode, owner, time):
        names.append(name)
        times.add(time)
        want = 0o755 if name in PROGRAMS else 0o644
        if not regular:
            found.append(f"{name}: not a regular file")
        elif mode != want:
            found.append(f"{name}: permissions {mode:04o}, want {want:04o}")
        if owner is not None and owner != (0, 0, "root", "root"):
            found.append(f"{name}: owner {owner[2] or owner[0]}:{owner[3] or owner[1]}, want root:root")

    try:
        if path.endswith(".zip"):
            with zipfile.ZipFile(path) as z:
                for i in z.infolist():
                    unix = i.external_attr >> 16
                    entry(i.filename, stat.S_ISREG(unix) or (unix == 0 and not i.is_dir()), unix & 0o777, None, i.date_time)
        else:
            with tarfile.open(path, "r:gz") as t:
                for m in t:
                    entry(m.name, m.isfile(), m.mode & 0o777, (m.uid, m.gid, m.uname, m.gname), m.mtime)
    except (OSError, tarfile.TarError, zipfile.BadZipFile) as err:
        return [f"cannot be read: {err}"]
    if not any(name in PROGRAMS for name in names):
        found.append("no program")
    if len(times) > 1:
        found.append(f"{len(times)} different times among {len(names)} entries, want one")
    return found


def check_image(stream):
    """Findings for the root file system of an image, one line each."""
    found, program, licences = [], False, 0
    try:
        with tarfile.open(fileobj=stream, mode="r|") as t:
            for m in t:
                name = m.name
                while name.startswith("./"):
                    name = name[2:]
                name = name.strip("/")
                mode = m.mode & 0o777
                below = name == IMAGE_LICENCES or name.startswith(IMAGE_LICENCES + "/")
                if name == IMAGE_PROGRAM:
                    program = True
                    if not m.isfile() or mode & 0o005 != 0o005:
                        found.append(f"/{name}: permissions {mode:04o}, not every user can run it")
                elif m.isdir() and (below or name in IMAGE_DIRS):
                    if mode & 0o005 != 0o005:
                        found.append(f"/{name}/: permissions {mode:04o}, not every user can enter it")
                elif below and m.isfile():
                    licences += 1
                    if not mode & 0o004:
                        found.append(f"/{name}: permissions {mode:04o}, not every user can read it")
                elif below:
                    found.append(f"/{name}: neither a file nor a directory")
        while stream.read(1 << 16):  # whoever writes the stream meets no closed pipe
            pass
    except (OSError, tarfile.TarError) as err:
        return [f"cannot be read: {err}"]
    if not program:
        found.append(f"no /{IMAGE_PROGRAM}")
    if not licences:
        found.append(f"no file below /{IMAGE_LICENCES}")
    return found


def report(what, found):
    """Prints the first findings and says how many more there are."""
    for line in found[:8]:
        print(f"{what}: {line}", file=sys.stderr)
    if len(found) > 8:
        print(f"{what}: and {len(found) - 8} more", file=sys.stderr)
    return bool(found)


def main(argv):
    if len(argv) >= 3 and argv[1] == "archive":
        failed = [report(path, check_archive(path)) for path in argv[2:]]
        return 1 if any(failed) else 0
    if argv[1:] == ["image"]:
        return 1 if report("image", check_image(sys.stdin.buffer)) else 0
    print("usage: check_artifact_metadata.py archive FILE... | image < ROOTFS.tar", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
