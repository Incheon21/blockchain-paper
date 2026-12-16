#!/usr/bin/env python3
"""Issue many diplomas at once on the running demo (real ledger), as the registrar of one institution.

  python3 native-fabric/issue-bulk.py [--org itb|univb] [--count N] [--name TEXT]
  make demo-native-fabric-issue ORG=itb COUNT=20

Takes the graduated students of that institution from the SIAKAD mock that have no diploma yet (certificate
number not in the registrar's list), and issues them one after another through the normal backend API, so every
issuance goes through the oracle and onto the ledger. Watch the blocks with: make demo-native-fabric-follow
DEMO ONLY: uses the DEV_AUTH token endpoint and the public demo SIAKAD key.
"""
import argparse, json, sys, time, urllib.request, urllib.error

BACKEND = "http://127.0.0.1:8080"
SIAKAD = "http://127.0.0.1:8091"
SIAKAD_KEY = "dev-siakad-key-change-me"
ORGS = {"itb": ("ITBMSP", "itb-registrar1"), "univb": ("UnivBMSP", "univb-registrar1")}


def call(method, url, body=None, headers=None, timeout=120):
    data = json.dumps(body).encode() if body is not None else None
    h = {"Content-Type": "application/json", **(headers or {})}
    req = urllib.request.Request(url, data=data, headers=h, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            raw = r.read()
            return r.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except Exception:
            return e.code, {"message": raw.decode(errors="replace")[:200]}


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--org", choices=sorted(ORGS), default="itb")
    ap.add_argument("--count", type=int, default=10, help="how many diplomas to issue (default 10, 0 = all)")
    ap.add_argument("--name", default="", help="only students whose name or program contains this text")
    a = ap.parse_args()
    msp, user = ORGS[a.org]

    st, tok = call("POST", BACKEND + "/dev/token", {"user": user})
    if st != 200:
        sys.exit(f"cannot get a dev token ({st}). Is the demo running? make demo-native-fabric")
    auth = {"Authorization": "Bearer " + tok["access_token"]}

    st, sj = call("GET", SIAKAD + "/demo/students", headers={"X-API-Key": SIAKAD_KEY})
    if st != 200:
        sys.exit(f"cannot read SIAKAD ({st}). The demo panel must be on (it is in demo-native-fabric).")
    st, issued = call("GET", BACKEND + "/api/v1/diplomas", headers=auth)
    done = {d.get("certificateNumber") for d in (issued.get("items") if isinstance(issued, dict) else issued) or []}

    todo = [s for s in sj["students"]
            if s["institution"] == msp and s["status"] == "GRADUATED" and s["certificateNumber"] not in done
            and (not a.name or a.name.lower() in (s["name"] + " " + s["program"]).lower())]
    todo.sort(key=lambda s: s["certificateNumber"])
    if a.count > 0:
        todo = todo[: a.count]
    if not todo:
        sys.exit("nobody left to issue for this institution (everyone graduated already has a diploma).")

    print(f"Issuing {len(todo)} diplomas as {user} ({msp}) on the real ledger ...")
    ok = bad = 0
    t0 = time.time()
    for i, s in enumerate(todo, 1):
        claims = {"name": s["name"], "nim": s["nim"], "program": s["program"],
                  "graduationDate": s["graduationDate"], "certificateNumber": s["certificateNumber"]}
        t = time.time()
        code, r = call("POST", BACKEND + "/api/v1/diplomas", {"claims": claims}, auth)
        if code == 201:
            ok += 1
            print(f"  [{i}/{len(todo)}] OK    {s['name']:<24} {r['diplomaId']}  ({time.time() - t:.1f}s)")
        else:
            bad += 1
            print(f"  [{i}/{len(todo)}] GAGAL {s['name']:<24} HTTP {code} {r.get('code', '')} {r.get('message', '')[:90]}")
    print(f"Selesai: {ok} berhasil, {bad} gagal, {time.time() - t0:.0f} detik. Lihat daftarnya di dashboard institusi atau http://localhost:8091/demo")


if __name__ == "__main__":
    main()
