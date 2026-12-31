"""Package a prepared RainCough release directory with explicit Unix modes.

Usage:
    python tools/package-release.py <release_dir> <output.tar.gz>
"""
import pathlib
import sys
import tarfile


def main():
    if len(sys.argv) != 3:
        raise SystemExit(__doc__)
    root = pathlib.Path(sys.argv[1]).resolve()
    archive = pathlib.Path(sys.argv[2]).resolve()
    if not (root / "raincough").is_file() or not (root / "VERSION").is_file():
        raise SystemExit("release directory must contain raincough and VERSION")
    with tarfile.open(archive, "w:gz") as tf:
        for path in sorted(root.rglob("*")):
            rel = path.relative_to(root).as_posix()
            ti = tf.gettarinfo(str(path), arcname=root.name + "/" + rel)
            ti.uid = ti.gid = 0
            ti.uname = ti.gname = "root"
            if path.is_dir():
                ti.mode = 0o755
                tf.addfile(ti)
            else:
                # Windows cannot express executable bits on disk; set them in tar.
                ti.mode = 0o755 if path.name == "raincough" else 0o644
                with path.open("rb") as f:
                    tf.addfile(ti, f)
    print(archive)


if __name__ == "__main__":
    main()
