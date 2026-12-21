"""Throwaway proof of wave OF0: join the cgroup samples with the stage marks of t6-load.mjs.

For each stage it prints the memory in use at the end of the stage, the highest memory and process
count seen up to then, and the processor seconds spent since the previous stage.
  load-summary.py <samples file> <stage log>
"""
import sys


def read_samples(path):
    rows = []
    peak = None
    with open(path, encoding="utf-8") as f:
        for line in f:
            parts = line.split()
            if parts and parts[0] == "peak":
                peak = parts[1]
            elif len(parts) == 4:
                rows.append(tuple(int(p) for p in parts))
    return rows, peak


def read_stages(path):
    stages = []
    with open(path, encoding="utf-8") as f:
        for line in f:
            epoch, name = line.split(" ", 1)
            stages.append((int(epoch), name.strip()))
    return stages


def main():
    rows, peak = read_samples(sys.argv[1])
    stages = read_stages(sys.argv[2])
    mib = 1024 * 1024
    previous_cpu = rows[0][3] if rows else 0
    print(f"{'stage':44} {'mem MiB':>8} {'peak so far':>12} {'pids':>5} {'cpu s since last':>17}")
    for epoch, name in stages:
        upto = [r for r in rows if r[0] <= epoch]
        if not upto:
            continue
        now = upto[-1]
        print(f"{name:44} {now[1] / mib:8.0f} {max(r[1] for r in upto) / mib:12.0f} {max(r[2] for r in upto):5d} {(now[3] - previous_cpu) / 1e6:17.1f}")
        previous_cpu = now[3]
    if peak and peak != "na":
        print(f"memory.peak of the container cgroup: {int(peak) / mib:.0f} MiB")


if __name__ == "__main__":
    main()
