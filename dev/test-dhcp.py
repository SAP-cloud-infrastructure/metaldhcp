#!/usr/bin/env python3
# SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
# SPDX-License-Identifier: Apache-2.0
#
# Smoke-test metaldhcp running in the local kind cluster (make tilt-up).
# Sends relay-style DHCP DISCOVERs via scapy, captures OFFERs, and checks
# the response fields. Requires the metaldhcp pod to be ready.

import argparse
import fnmatch
import ipaddress
import json
import os
import random
import subprocess
import sys
import time

CONTEXT = os.environ.get("KUBE_CONTEXT", "kind-metaldhcp")
NS = "metaldhcp-system"

DELL_MAC   = "18:66:da:00:11:01"   # Dell
HPE_MAC    = "04:09:73:00:11:02"   # Hewlett Packard Enterprise
LENOVO_MAC = "10:c5:95:00:11:03"   # Lenovo — MAC static lease → 192.168.100.200

CID_MAC            = "de:ad:be:ef:00:01"  # MAC not in any macList
CID_FILTER_CLIENT  = "cc0304ddee"          # in clientIdList, no static lease → dynamic IP
UNKNOWN_MAC        = "de:ad:be:ef:ff:ff"  # not in any macList
UNKNOWN_CLIENT     = "aabbccddeeff"        # not in clientIdList

# Path 1: config stores ASCII "TESTSERIAL"; client sends those same ASCII bytes on the wire.
CID_STATIC_ASCII        = "TESTSERIAL"
CID_STATIC_ASCII_WIRE   = CID_STATIC_ASCII.encode().hex()   # 5445535453455249414c

# Path 2: config stores hex "5445535453455249414c32" (= "TESTSERIAL2" encoded); client sends TESTSERIAL2 bytes.
CID_STATIC_HEX_SERIAL   = "TESTSERIAL2"
CID_STATIC_HEX_WIRE     = CID_STATIC_HEX_SERIAL.encode().hex()  # 5445535453455249414c32 == the config value

GIADDR_A = "192.168.100.50"  # relay IP for pool 192.168.100.0/24
GIADDR_B = "10.0.2.50"       # relay IP for pool 10.0.2.0/24
GIADDR_C = "10.0.3.50"       # relay IP for the runtime-created external subnet
GIADDR_D = "10.0.4.50"       # relay IP for the rangeStart enforcement subnet

_passed = 0
_failed = 0


def ok(msg):
    global _passed
    print(f"\033[32m    PASS: {msg}\033[0m")
    _passed += 1


def fail(msg):
    global _failed
    print(f"\033[31m    FAIL: {msg}\033[0m", file=sys.stderr)
    _failed += 1


def kubectl(*args):
    return subprocess.run(
        ["kubectl", "--context", CONTEXT, *args],
        capture_output=True, text=True,
    )


def exec_debug(code, *args):
    """Run code as python3 inside the debug container with args as sys.argv[1:]."""
    r = subprocess.run(
        ["kubectl", "--context", CONTEXT,
         "exec", "-i", "-n", NS, "deploy/metaldhcp", "-c", "debug",
         "--", "python3", "-", *args],
        input=code, capture_output=True, text=True,
    )
    return r.stdout


# ---------------------------------------------------------------------------
# Python code templates executed inside the container (scapy lives there)
# ---------------------------------------------------------------------------

_DISCOVER_CODE = """\
import sys, threading, time
from scapy.all import *

mac_str = sys.argv[1]
giaddr  = sys.argv[2]
cid_hex = sys.argv[3] if len(sys.argv) > 3 else ""
vclass  = sys.argv[4] if len(sys.argv) > 4 else ""
ipxe    = sys.argv[5] if len(sys.argv) > 5 else ""

offers  = []
started = threading.Event()

def capture():
    started.set()
    pkts = sniff(iface="veth0-server",
                 filter="udp and src port 67 and dst port 67",
                 count=1, timeout=4)
    offers.extend(pkts)

t = threading.Thread(target=capture, daemon=True)
t.start()
started.wait()
time.sleep(0.05)

opts = [("message-type", "discover")]
if cid_hex:
    opts.append((61, b'\\x00' + bytes.fromhex(cid_hex)))
if vclass:
    opts.append(("vendor_class_id", vclass.encode()))
if ipxe:
    opts.append((175, b"\\x01"))  # iPXE encapsulated options — the phase-2 marker
opts.append("end")

pkt = (Ether(src=mac_str, dst="ff:ff:ff:ff:ff:ff") /
       IP(src="0.0.0.0", dst="255.255.255.255") /
       UDP(sport=68, dport=67) /
       BOOTP(chaddr=mac2str(mac_str), giaddr=giaddr) /
       DHCP(options=opts))
sendp(pkt, iface="veth0", verbose=False)

t.join(timeout=5)
if not offers or BOOTP not in offers[0]:
    sys.exit(0)

o  = offers[0]
bp = o[BOOTP]
print(f"YIADDR={bp.yiaddr}")
od = {}
for opt in o[DHCP].options:
    if isinstance(opt, (list, tuple)) and len(opt) >= 2 and isinstance(opt[0], str) and opt[0] != "end":
        od[opt[0]] = list(opt[1:]) if len(opt) > 2 else opt[1]
if "router" in od:
    print(f"ROUTER={od['router']}")
if "name_server" in od:
    ns = od["name_server"]
    print(f"DNS={','.join(str(x) for x in (ns if isinstance(ns, list) else [ns]))}")
if "domain" in od:
    d = od["domain"]
    print(f"DOMAIN={d.decode() if isinstance(d, bytes) else d}")
if "NTP_server" in od:
    ntp = od["NTP_server"]
    print(f"NTP={','.join(str(x) for x in (ntp if isinstance(ntp, list) else [ntp]))}")
if "server_id" in od:
    print(f"SERVER_ID={od['server_id']}")
if "lease_time" in od:
    print(f"LEASE_TIME={od['lease_time']}")
if "tftp_server_name" in od:
    ts = od["tftp_server_name"]
    print(f"TFTP_SERVER={ts.decode() if isinstance(ts, bytes) else ts}")
if "boot-file-name" in od:
    bf = od["boot-file-name"]
    print(f"BOOTFILE={bf.decode() if isinstance(bf, bytes) else bf}")
"""

_REQUEST_CODE = """\
import sys, threading, time
from scapy.all import *

mac_str = sys.argv[1]
giaddr  = sys.argv[2]

def send_recv(opts):
    pkts    = []
    started = threading.Event()
    done    = threading.Event()

    def capture():
        started.set()
        p = sniff(iface="veth0-server",
                  filter="udp and src port 67 and dst port 67",
                  count=1, timeout=4)
        pkts.extend(p)
        done.set()

    t = threading.Thread(target=capture, daemon=True)
    t.start()
    started.wait()
    time.sleep(0.05)

    pkt = (Ether(src=mac_str, dst="ff:ff:ff:ff:ff:ff") /
           IP(src="0.0.0.0", dst="255.255.255.255") /
           UDP(sport=68, dport=67) /
           BOOTP(chaddr=mac2str(mac_str), giaddr=giaddr) /
           DHCP(options=opts))
    sendp(pkt, iface="veth0", verbose=False)
    done.wait(timeout=5)
    return pkts[0] if pkts else None

offer = send_recv([("message-type", "discover"), "end"])
if not offer or BOOTP not in offer:
    sys.exit(0)

offered_ip = offer[BOOTP].yiaddr
oo = {}
for opt in offer[DHCP].options:
    if isinstance(opt, (list, tuple)) and len(opt) >= 2:
        oo[opt[0]] = opt[1]
server_id = oo.get("server_id", "0.0.0.0")

ack = send_recv([("message-type", "request"),
                 ("server_id", server_id),
                 ("requested_addr", offered_ip),
                 "end"])
if not ack or BOOTP not in ack:
    sys.exit(0)

bp = ack[BOOTP]
print(f"YIADDR={bp.yiaddr}")
ad = {}
for opt in ack[DHCP].options:
    if isinstance(opt, (list, tuple)) and len(opt) >= 2 and isinstance(opt[0], str) and opt[0] != "end":
        ad[opt[0]] = list(opt[1:]) if len(opt) > 2 else opt[1]
if "router" in ad:
    print(f"ROUTER={ad['router']}")
if "server_id" in ad:
    print(f"SERVER_ID={ad['server_id']}")
if "lease_time" in ad:
    print(f"LEASE_TIME={ad['lease_time']}")
"""

_SETUP_CODE = """\
import subprocess, sys
giaddr_a, giaddr_b = sys.argv[1], sys.argv[2]
r = subprocess.run(["ip", "addr", "show", "veth0-server"], capture_output=True, text=True)
if "10.0.2." not in r.stdout:
    subprocess.run(["ip", "addr", "add", "10.0.2.1/24", "dev", "veth0-server"])
veth0_mac = open("/sys/class/net/veth0/address").read().strip()
for giaddr in [giaddr_a, giaddr_b]:
    subprocess.run(["ip", "neigh", "replace", giaddr, "lladdr", veth0_mac,
                    "dev", "veth0-server", "nud", "permanent"])
"""

_SETUP_C_CODE = """\
import subprocess
r = subprocess.run(["ip", "addr", "show", "veth0-server"], capture_output=True, text=True)
if "10.0.3." not in r.stdout:
    subprocess.run(["ip", "addr", "add", "10.0.3.1/24", "dev", "veth0-server"])
veth0_mac = open("/sys/class/net/veth0/address").read().strip()
subprocess.run(["ip", "neigh", "replace", "10.0.3.50", "lladdr", veth0_mac,
                "dev", "veth0-server", "nud", "permanent"])
"""

_SETUP_D_CODE = """\
import subprocess
r = subprocess.run(["ip", "addr", "show", "veth0-server"], capture_output=True, text=True)
if "10.0.4." not in r.stdout:
    subprocess.run(["ip", "addr", "add", "10.0.4.1/24", "dev", "veth0-server"])
veth0_mac = open("/sys/class/net/veth0/address").read().strip()
subprocess.run(["ip", "neigh", "replace", "10.0.4.50", "lladdr", veth0_mac,
                "dev", "veth0-server", "nud", "permanent"])
"""

_NO_POOL_CODE = """\
from scapy.all import *
mac = "18:66:da:ff:ff:ff"
pkt = (Ether(src=mac, dst="ff:ff:ff:ff:ff:ff") /
       IP(src="0.0.0.0", dst="255.255.255.255") /
       UDP(sport=68, dport=67) /
       BOOTP(chaddr=mac2str(mac), giaddr="10.255.255.1") /
       DHCP(options=[("message-type", "discover"), "end"]))
sendp(pkt, iface="veth0", verbose=False)
"""

_TFTP_CODE = """\
import socket, struct, sys
filename = sys.argv[1] if len(sys.argv) > 1 else "snponly.efi"
s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
s.settimeout(5)
s.sendto(b"\\x00\\x01" + filename.encode() + b"\\x00octet\\x00", ("127.0.0.1", 69))
data = b""
expected_block = 1
while True:
    pkt, addr = s.recvfrom(65535)
    opcode = struct.unpack("!H", pkt[:2])[0]
    assert opcode == 3, f"expected DATA (3), got opcode {opcode}: {pkt[4:]!r}"
    block = struct.unpack("!H", pkt[2:4])[0]
    assert block == expected_block, f"expected block {expected_block}, got {block}"
    chunk = pkt[4:]
    data += chunk
    s.sendto(struct.pack("!HH", 4, block), addr)
    expected_block += 1
    if len(chunk) < 512:  # final (short) block ends the transfer
        break
assert len(data) > 0, "empty file"
sys.stdout.buffer.write(data)
"""


def parse_offer(output):
    result = {}
    for line in output.splitlines():
        if "=" in line:
            k, _, v = line.partition("=")
            result[k.strip()] = v.strip()
    return result


def dhcp_relay(mac, giaddr, *, cid=None, vclass=None, ipxe=False):
    """Send a relay DHCP DISCOVER, return parsed OFFER fields or {}."""
    return parse_offer(exec_debug(
        _DISCOVER_CODE, mac, giaddr, cid or "", vclass or "", "1" if ipxe else ""))


def dhcp_request_relay(mac, giaddr):
    """Full DISCOVER→OFFER→REQUEST→ACK relay exchange, return ACK fields or {}."""
    return parse_offer(exec_debug(_REQUEST_CODE, mac, giaddr))


def cidr_contains(ip, cidr):
    return ipaddress.ip_address(ip) in ipaddress.ip_network(cidr, strict=False)


def wait_for_pod():
    print("==> Waiting for metaldhcp pod to be ready...")
    subprocess.run([
        "kubectl", "--context", CONTEXT, "-n", NS,
        "wait", "--for=condition=ready", "pod",
        "-l", "app.kubernetes.io/name=metaldhcp", "--timeout=60s",
    ], check=True)


def setup_routing():
    print("==> Setup: ensure veth0-server can route responses to both pool subnets")
    exec_debug(_SETUP_CODE, GIADDR_A, GIADDR_B)


def print_leases():
    print()
    print("==> Leases:")
    print(kubectl("-n", NS, "get", "leases.dhcp.metal.ironcore.dev").stdout or "(none)")


# ---------------------------------------------------------------------------
# Test scenarios — each is self-contained so it can run in isolation.
# ---------------------------------------------------------------------------

def t_pool_a():
    print("==> Relay DISCOVER — Dell MAC, pool 192.168.100.0/24")
    ip = dhcp_relay(DELL_MAC, GIADDR_A).get("YIADDR", "")
    if not ip:
        fail("no OFFER received")
    elif cidr_contains(ip, "192.168.100.0/24"):
        ok(f"yiaddr {ip} is in 192.168.100.0/24")
    else:
        fail(f"yiaddr {ip} is NOT in 192.168.100.0/24")


def t_pool_b():
    print("==> Relay DISCOVER — HPE MAC, pool 10.0.2.0/24")
    ip = dhcp_relay(HPE_MAC, GIADDR_B).get("YIADDR", "")
    if not ip:
        fail("no OFFER received")
    elif cidr_contains(ip, "10.0.2.0/24"):
        ok(f"yiaddr {ip} is in 10.0.2.0/24")
    else:
        fail(f"yiaddr {ip} is NOT in 10.0.2.0/24")


def t_static_mac():
    print("==> Static lease — Lenovo MAC should get 192.168.100.200")
    ip = dhcp_relay(LENOVO_MAC, GIADDR_A).get("YIADDR", "")
    if not ip:
        fail("no OFFER received")
    elif ip == "192.168.100.200":
        ok(f"yiaddr {ip} matches static lease")
    else:
        fail(f"yiaddr {ip} — expected 192.168.100.200")


def t_lease_idempotent():
    print("==> Re-lease — Dell MAC should get the same IP twice")
    first = dhcp_relay(DELL_MAC, GIADDR_A).get("YIADDR", "")
    if not first:
        fail("no OFFER received on first DISCOVER")
        return
    second = dhcp_relay(DELL_MAC, GIADDR_A).get("YIADDR", "")
    if not second:
        fail("no OFFER received on re-lease")
    elif second == first:
        ok(f"yiaddr {second} matches first allocation (idempotent)")
    else:
        fail(f"yiaddr {second} — expected {first} on re-lease")


def t_options():
    print("==> DHCP options — OFFER for Dell MAC must carry DNS, domain, NTP")
    r = dhcp_relay(DELL_MAC, GIADDR_A)
    if r.get("DNS"):
        ok(f"option 6  DNS={r['DNS']}")
    else:
        fail("option 6 (DNS) missing")
    if r.get("DOMAIN"):
        ok(f"option 15 domain={r['DOMAIN']}")
    else:
        fail("option 15 (domain) missing")
    if r.get("NTP"):
        ok(f"option 42 NTP={r['NTP']}")
    else:
        fail("option 42 (NTP) missing")


def t_relay_required():
    print("==> No-relay drop — giaddr=0.0.0.0 must be silently dropped")
    r = dhcp_relay(DELL_MAC, "0.0.0.0")
    if not r:
        ok("no OFFER for direct request (relay required)")
    else:
        fail(f"unexpected OFFER received: {r}")


def t_pool_nomatch():
    print("==> No-pool drop — giaddr not in any subnet → NoPoolFound event")
    exec_debug(_NO_POOL_CODE)
    time.sleep(2)
    ev = kubectl("-n", NS, "get", "events",
                 "--field-selector", "reason=NoPoolFound", "--no-headers")
    count = sum(1 for line in ev.stdout.splitlines() if line.strip())
    if count > 0:
        ok(f"NoPoolFound event emitted ({count} event(s))")
    else:
        fail("NoPoolFound event not found")


def t_lease_record():
    print("==> Lease — REQUEST for each MAC must create a Lease CR named after the IP")

    def check_lease(label, mac, giaddr, expected_ip=None):
        ack = dhcp_request_relay(mac, giaddr)
        ip = ack.get("YIADDR", "")
        if not ip:
            fail(f"{label}: no ACK received for REQUEST")
            return
        if expected_ip and ip != expected_ip:
            fail(f"{label}: ACK yiaddr={ip} — expected {expected_ip}")
            return
        ok(f"{label}: ACK yiaddr={ip}")
        lease_name = ip.replace(".", "-")
        r = kubectl("-n", NS, "get", "dl", lease_name, "-o", "jsonpath={.spec.ip}")
        lease_ip = r.stdout.strip()
        if lease_ip == ip:
            ok(f"{label}: Lease {lease_name} .spec.ip={lease_ip}")
        else:
            fail(f"{label}: Lease {lease_name} not found or ip mismatch"
                 f" (got '{lease_ip}', expected '{ip}')")
        rr = kubectl("-n", NS, "get", "dl", lease_name,
                     "-o", "jsonpath={.spec.renewedAt}")
        renewed = rr.stdout.strip()
        if renewed:
            ok(f"{label}: Lease {lease_name} .spec.renewedAt={renewed}")
        else:
            fail(f"{label}: Lease {lease_name} .spec.renewedAt is empty")

    check_lease("Dell",   DELL_MAC,   GIADDR_A)
    check_lease("HPE",    HPE_MAC,    GIADDR_B)
    check_lease("Lenovo", LENOVO_MAC, GIADDR_A, "192.168.100.200")


def t_tftp_fetch():
    print("==> TFTP — fetch snponly.efi from tftpd sidecar")
    r = kubectl("-n", NS, "get", "pod",
                "-l", "app.kubernetes.io/name=metaldhcp",
                "-o", "jsonpath={.items[0].spec.containers[*].name}")
    if "tftpd" not in r.stdout.split():
        print("    SKIP: tftpd container not present (set tftp.enabled=true in dev/values.yaml)")
    else:
        out = exec_debug(_TFTP_CODE, "snponly.efi")
        ok(f"TFTP snponly.efi received ({len(out)} bytes)")


def t_tftp_bootscript():
    print("==> TFTP — inline bootscript (tftp.bootScripts) is served from /ipxe")
    r = kubectl("-n", NS, "get", "pod",
                "-l", "app.kubernetes.io/name=metaldhcp",
                "-o", "jsonpath={.items[0].spec.containers[*].name}")
    if "tftpd" not in r.stdout.split():
        print("    SKIP: tftpd container not present (set tftp.enabled=true in dev/values.yaml)")
        return
    out = exec_debug(_TFTP_CODE, "test-boot.ipxe")
    if "metaldhcp-bootscript-marker" in out:
        ok(f"inline bootscript test-boot.ipxe served with expected content ({len(out)} bytes)")
    else:
        fail(f"test-boot.ipxe content missing marker — got {out[:200]!r}")


def t_tftp_bootscript_select():
    print("==> tftpFiles — option 60 PXEClient:Arch:00000 → option 67 test-boot.ipxe (inline)")
    r = dhcp_relay(DELL_MAC, GIADDR_A, vclass="PXEClient:Arch:00000:UNDI:003000")
    bootfile = r.get("BOOTFILE", "")
    if not r:
        fail("no OFFER received for x86-BIOS arch DISCOVER")
    elif bootfile == "test-boot.ipxe":
        ok(f"option 67 bootfile={bootfile} selected by vendor class (inline bootscript)")
    else:
        fail(f"option 67 bootfile={bootfile!r} — expected test-boot.ipxe")


def t_filter_admit():
    print("==> clientIdList admit — MAC not in macList, clientId in clientIdList → OFFER")
    ip = dhcp_relay(CID_MAC, GIADDR_A, cid=CID_FILTER_CLIENT).get("YIADDR", "")
    if not ip:
        fail("no OFFER — expected admit via clientIdList")
    elif cidr_contains(ip, "192.168.100.0/24"):
        ok(f"yiaddr {ip} — admitted via clientIdList (MAC not in macList)")
    else:
        fail(f"yiaddr {ip} is NOT in 192.168.100.0/24")


def t_static_cid():
    print("==> clientId static lease (ASCII config) — TESTSERIAL bytes → 192.168.100.201")
    ip = dhcp_relay(CID_MAC, GIADDR_A, cid=CID_STATIC_ASCII_WIRE).get("YIADDR", "")
    if not ip:
        fail("no OFFER for ASCII clientId static lease")
    elif ip == "192.168.100.201":
        ok(f"yiaddr {ip} matches ASCII clientId static lease")
    else:
        fail(f"yiaddr {ip} — expected 192.168.100.201")


def t_static_ascii_cid():
    print("==> clientId static lease (hex config) — TESTSERIAL2 bytes → 192.168.100.202")
    ip = dhcp_relay(CID_MAC, GIADDR_A, cid=CID_STATIC_HEX_WIRE).get("YIADDR", "")
    if not ip:
        fail("no OFFER for hex-config clientId static lease")
    elif ip == "192.168.100.202":
        ok(f"yiaddr {ip} matches hex-config clientId static lease")
    else:
        fail(f"yiaddr {ip} — expected 192.168.100.202")


def t_filter_drop():
    print("==> clientId drop — MAC not in macList, clientId not in clientIdList → no OFFER")
    r = dhcp_relay(UNKNOWN_MAC, GIADDR_A, cid=UNKNOWN_CLIENT)
    if not r:
        ok("no OFFER for unknown MAC/clientId (allow mode, not in any list)")
    else:
        fail(f"unexpected OFFER received: {r}")


def t_tftp_x64():
    print("==> tftpFiles — option 60 PXEClient:Arch:00007 (x86-64) → option 67 snponly.efi")
    r = dhcp_relay(DELL_MAC, GIADDR_A, vclass="PXEClient:Arch:00007:UNDI:003000")
    bootfile = r.get("BOOTFILE", "")
    if not r:
        fail("no OFFER received for x86-64 arch DISCOVER")
    elif bootfile == "snponly.efi":
        ok(f"option 67 bootfile={bootfile} selected by x86-64 vendor class")
    else:
        fail(f"option 67 bootfile={bootfile!r} — expected snponly.efi")


def t_tftp_arm64():
    print("==> tftpFiles — option 60 PXEClient:Arch:00014 (ARM64) → option 67 ipxe-arm64.efi")
    r = dhcp_relay(DELL_MAC, GIADDR_A, vclass="PXEClient:Arch:00014:UNDI:003000")
    bootfile = r.get("BOOTFILE", "")
    if not r:
        fail("no OFFER received for ARM64 arch DISCOVER")
    elif bootfile == "ipxe-arm64.efi":
        ok(f"option 67 bootfile={bootfile} selected by ARM64 vendor class")
    else:
        fail(f"option 67 bootfile={bootfile!r} — expected ipxe-arm64.efi (fell through to fallback?)")


def t_tftp_fallback():
    print("==> tftpFiles — unmatched option 60 → option 67 fallback.efi")
    r = dhcp_relay(DELL_MAC, GIADDR_A, vclass="PXEClient:Arch:00099:UNDI:003000")
    bootfile = r.get("BOOTFILE", "")
    if not r:
        fail("no OFFER received for unmatched arch DISCOVER")
    elif bootfile == "fallback.efi":
        ok(f"option 67 bootfile={bootfile} selected via fallback entry")
    else:
        fail(f"option 67 bootfile={bootfile!r} — expected fallback.efi")


def t_ipxe_chain():
    print("==> iPXE phase 2 (option 175) → option 67 chain URL with ${uuid}")
    r = dhcp_relay(DELL_MAC, GIADDR_A, ipxe=True)
    bootfile = r.get("BOOTFILE", "")
    expected = "https://boot-operator.example.com/boot/ipxe/${uuid}"
    if not r:
        fail("no OFFER received for iPXE phase-2 DISCOVER")
    elif bootfile == expected:
        ok(f"option 67 bootfile={bootfile} (iPXE chain URL)")
    else:
        fail(f"option 67 bootfile={bootfile!r} — expected {expected}")


def t_ipxe_nobooturl():
    print("==> iPXE phase 2 without pool bootURL → no option 67")
    r = dhcp_relay(HPE_MAC, GIADDR_B, ipxe=True)  # pool 10.0.2.0/24 has no bootURL
    if not r:
        fail("no OFFER received for iPXE phase-2 DISCOVER (no bootURL)")
    elif r.get("BOOTFILE"):
        fail(f"expected no option 67, got bootfile={r['BOOTFILE']!r}")
    else:
        ok("no option 67 for iPXE phase without a pool bootURL")


def t_publish_static_leases():
    print("==> publishStaticLeases — Lease CRs must exist at startup for static entries")

    def check_static_lease(label, lease_name, expected_mac="", expected_cid=""):
        r = kubectl("-n", NS, "get", "dl", lease_name, "-o",
                    "jsonpath={.spec.macAddress},{.spec.clientID}", "--ignore-not-found")
        out = r.stdout.strip()
        if not out:
            fail(f"{label}: Lease {lease_name} not found")
            return
        parts = out.split(",")
        got_mac = parts[0] if len(parts) > 0 else ""
        got_cid = parts[1] if len(parts) > 1 else ""
        if expected_mac and got_mac != expected_mac:
            fail(f"{label}: Lease {lease_name} macAddress={got_mac!r} — expected {expected_mac!r}")
        elif expected_cid and got_cid != expected_cid:
            fail(f"{label}: Lease {lease_name} clientID={got_cid!r} — expected {expected_cid!r}")
        else:
            ok(f"{label}: Lease {lease_name} present (mac={got_mac!r} cid={got_cid!r})")

    check_static_lease("MAC static",          "192-168-100-200", expected_mac=LENOVO_MAC)
    check_static_lease("clientId ASCII config", "192-168-100-201", expected_cid=CID_STATIC_ASCII)
    check_static_lease("clientId hex config",   "192-168-100-202", expected_cid=CID_STATIC_HEX_WIRE)


def t_renewed_at():
    print("==> renewedAt — empty when a static lease is added to a subnet, set once requested")
    subnet_cr = "subnet-192-168-100-0-24"  # cidrToCRName("192.168.100.0/24")

    # A fresh locally-administered MAC + a static IP outside the dynamic range (.10-.100),
    # so the entry is new to the running server's in-memory statics map on every run.
    mac = "02:%02x:%02x:%02x:%02x:%02x" % tuple(random.randint(0, 255) for _ in range(5))
    ip = f"192.168.100.{random.randint(210, 250)}"
    lease_name = ip.replace(".", "-")
    hostname = "node-test-static"

    # Append the static lease to the externally-synced Subnet CR. Capture the original
    # list so cleanup restores the CR exactly.
    r = kubectl("-n", NS, "get", "sn", subnet_cr, "-o", "json")
    if r.returncode != 0:
        fail(f"could not read Subnet {subnet_cr}: {r.stderr.strip()}")
        return
    orig = json.loads(r.stdout).get("spec", {}).get("staticLeases", [])
    desired = orig + [{"mac": mac, "ip": ip, "hostname": hostname}]
    kubectl("-n", NS, "patch", "sn", subnet_cr, "--type=merge",
            "-p", json.dumps({"spec": {"staticLeases": desired}}))

    try:
        # A DISCOVER makes the server seed the new static and publish its Lease CR via the
        # config path (renewed=false), without stamping renewedAt — only a REQUEST does that.
        off = dhcp_relay(mac, GIADDR_A)
        if off.get("YIADDR", "") != ip:
            fail(f"seed: DISCOVER for {mac} offered {off.get('YIADDR', '')!r} — expected {ip}")
            return

        renewed = None
        for _ in range(30):
            r = kubectl("-n", NS, "get", "dl", lease_name,
                        "-o", "jsonpath={.spec.renewedAt}", "--ignore-not-found")
            if r.stdout.strip() or _lease_exists(lease_name):
                renewed = r.stdout.strip()
                break
            time.sleep(1)
        if renewed is None:
            fail(f"added static Lease {lease_name} was not published")
            return
        if renewed == "":
            ok(f"added static Lease {lease_name} has empty .spec.renewedAt")
        else:
            fail(f"added static Lease {lease_name} .spec.renewedAt={renewed!r} — expected empty")
        print("    --- after seed (no DHCP REQUEST yet) ---")
        print(kubectl("-n", NS, "get", "dl", lease_name, "-o", "wide").stdout.rstrip())

        # Now actually request the IP from that MAC and confirm renewedAt is stamped.
        ack = dhcp_request_relay(mac, GIADDR_A)
        if ack.get("YIADDR", "") != ip:
            fail(f"renew: REQUEST for {mac} ACKed {ack.get('YIADDR', '')!r} — expected {ip}")
            return
        r = kubectl("-n", NS, "get", "dl", lease_name, "-o", "jsonpath={.spec.renewedAt}")
        renewed = r.stdout.strip()
        if renewed:
            ok(f"after REQUEST, Lease {lease_name} .spec.renewedAt={renewed}")
        else:
            fail(f"after REQUEST, Lease {lease_name} .spec.renewedAt is still empty")
        print("    --- after REQUEST ---")
        print(kubectl("-n", NS, "get", "dl", lease_name, "-o", "wide").stdout.rstrip())
    finally:
        kubectl("-n", NS, "patch", "sn", subnet_cr, "--type=merge",
                "-p", json.dumps({"spec": {"staticLeases": orig}}))
        kubectl("-n", NS, "delete", "dl", lease_name, "--ignore-not-found")


def _lease_exists(lease_name):
    r = kubectl("-n", NS, "get", "dl", lease_name,
                "-o", "jsonpath={.metadata.name}", "--ignore-not-found")
    return r.stdout.strip() == lease_name


def kubectl_apply(yaml_str):
    return subprocess.run(
        ["kubectl", "--context", CONTEXT, "apply", "-f", "-"],
        input=yaml_str, capture_output=True, text=True,
    )


def t_external_subnet():
    print("==> External Subnet CR — lease from an argora-managed subnet created at runtime")

    exec_debug(_SETUP_C_CODE)

    subnet_name = "subnet-10-0-3-0-24"
    static_mac = "02:aa:bb:cc:ee:01"
    static_ip = "10.0.3.200"
    lease_name = static_ip.replace(".", "-")

    kubectl("delete", "sn", subnet_name, "--ignore-not-found")
    kubectl("-n", NS, "delete", "dl", lease_name, "--ignore-not-found")

    subnet_yaml = f"""\
apiVersion: dhcp.metal.ironcore.dev/v1alpha1
kind: Subnet
metadata:
  name: {subnet_name}
  annotations:
    dhcp.metal.ironcore.dev/managed-by: argora
spec:
  cidr: 10.0.3.0/24
  gateway: 10.0.3.1
  mode: allowAll
  staticLeases:
  - mac: {static_mac}
    ip: {static_ip}
    hostname: node-external-static
"""
    r = kubectl_apply(subnet_yaml)
    if r.returncode != 0:
        fail(f"failed to create Subnet CR: {r.stderr.strip()}")
        return

    try:
        # The very first DHCP request triggers oobSubnetPools(), which finds the new CR
        # and seeds its static leases — no restart or resync wait needed.
        ip = dhcp_relay(static_mac, GIADDR_C).get("YIADDR", "")
        if not ip:
            fail("no OFFER received for static MAC in externally-managed subnet")
        elif ip == static_ip:
            ok(f"yiaddr {ip} matches static lease in runtime-created Subnet CR")
        else:
            fail(f"yiaddr {ip} — expected {static_ip}")
    finally:
        kubectl("delete", "sn", subnet_name, "--ignore-not-found")
        kubectl("-n", NS, "delete", "dl", lease_name, "--ignore-not-found")


def t_range_start():
    print("==> rangeStart — dynamic allocation after adding rangeStart must stay within window")

    exec_debug(_SETUP_D_CODE)

    subnet_name = "subnet-10-0-4-0-24"
    mac = "02:aa:bb:cc:ee:02"
    range_start = "10.0.4.100"

    kubectl("delete", "sn", subnet_name, "--ignore-not-found")
    for suffix in range(2, 101):
        kubectl("-n", NS, "delete", "dl", f"10-0-4-{suffix}", "--ignore-not-found")

    # Step 1: subnet without rangeStart → first free host
    r = kubectl_apply(f"""\
apiVersion: dhcp.metal.ironcore.dev/v1alpha1
kind: Subnet
metadata:
  name: {subnet_name}
  annotations:
    dhcp.metal.ironcore.dev/managed-by: argora
spec:
  cidr: 10.0.4.0/24
  gateway: 10.0.4.1
  mode: allowAll
""")
    if r.returncode != 0:
        fail(f"failed to create Subnet CR: {r.stderr.strip()}")
        return

    pre_ip = ""
    post_ip = ""
    try:
        pre_ip = dhcp_relay(mac, GIADDR_D).get("YIADDR", "")
        if not pre_ip:
            fail("no OFFER before rangeStart")
            return
        ok(f"pre-rangeStart allocation: yiaddr {pre_ip}")

        # Step 2: add rangeStart to the subnet (pool range narrowed)
        kubectl("patch", "sn", subnet_name, "--type=merge",
                "-p", json.dumps({"spec": {"rangeStart": range_start}}))

        # Step 3: same MAC requests again — must get an IP within [rangeStart, .254]
        post_ip = dhcp_relay(mac, GIADDR_D).get("YIADDR", "")
        if not post_ip:
            fail("no OFFER after rangeStart added")
        elif ipaddress.IPv4Address(post_ip) >= ipaddress.IPv4Address(range_start):
            ok(f"post-rangeStart allocation: yiaddr {post_ip} >= {range_start}")
        else:
            fail(f"post-rangeStart allocation: yiaddr {post_ip} is BELOW rangeStart {range_start}")
    finally:
        kubectl("delete", "sn", subnet_name, "--ignore-not-found")
        for ip in {pre_ip, post_ip} - {""}:
            kubectl("-n", NS, "delete", "dl", ip.replace(".", "-"), "--ignore-not-found")


# Ordered registry: name -> (description, function). "all" runs these in order.
# Names are grouped by feature (feature or feature-detail) so a partial token like
# "tftp", "pool", "static", "filter", "lease" or "ipxe" selects the whole group.
TESTS = {
    "pool-a":           ("Dell MAC allocates from pool 192.168.100.0/24", t_pool_a),
    "pool-b":           ("HPE MAC allocates from pool 10.0.2.0/24", t_pool_b),
    "pool-nomatch":     ("Unknown subnet emits a NoPoolFound event", t_pool_nomatch),
    "relay-required":   ("Direct request (giaddr=0) is dropped", t_relay_required),
    "filter-admit":     ("clientIdList admits a MAC not in macList", t_filter_admit),
    "filter-drop":      ("Unknown MAC and clientId get no OFFER", t_filter_drop),
    "static-mac":       ("MAC static lease returns its IP", t_static_mac),
    "static-cid":       ("clientId static lease returns its IP", t_static_cid),
    "static-ascii-cid": ("Plain ASCII clientId in config matches hex-encoded incoming", t_static_ascii_cid),
    "static-external":  ("Externally-managed Subnet CR is picked up on the first DHCP request", t_external_subnet),
    "range-start":      ("rangeStart is enforced when pool is narrowed after initial allocation", t_range_start),
    "lease-idempotent": ("Dell MAC re-lease returns the same IP", t_lease_idempotent),
    "lease-record":     ("REQUEST creates a Lease CR per MAC", t_lease_record),
    "publish-static":   ("publishStaticLeases creates CRs at startup without DHCP traffic", t_publish_static_leases),
    "renewed-at":       ("renewedAt is empty when a static is added, set after a REQUEST", t_renewed_at),
    "options":          ("OFFER carries DNS, domain, NTP options", t_options),
    "tftp-fetch":       ("tftpd sidecar serves snponly.efi", t_tftp_fetch),
    "tftp-bootscript":  ("Inline tftp.bootScripts file is served over TFTP", t_tftp_bootscript),
    "tftp-bootscript-select": ("Vendor class Arch:00000 selects the inline test-boot.ipxe", t_tftp_bootscript_select),
    "tftp-x64":         ("Vendor class Arch:00007 selects snponly.efi", t_tftp_x64),
    "tftp-arm64":       ("Vendor class Arch:00014 selects ipxe-arm64.efi", t_tftp_arm64),
    "tftp-fallback":    ("Unmatched vendor class selects fallback.efi", t_tftp_fallback),
    "ipxe-chain":       ("iPXE phase 2 (opt 175) sets the ${uuid} chain URL", t_ipxe_chain),
    "ipxe-nobooturl":   ("iPXE phase 2 with no pool bootURL sets no option 67", t_ipxe_nobooturl),
}


def main():
    parser = argparse.ArgumentParser(
        description="Smoke-test metaldhcp running in the local kind cluster.",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=(
            "test selection (each TEST arg is resolved independently):\n"
            "  exact      an exact test name runs just that test     (options)\n"
            "  partial    a substring selects every matching test     (tftp -> tftp-fetch,\n"
            "             i.e. a whole feature group                   tftp-x64, tftp-arm64, ...)\n"
            "  glob       shell-style wildcards * ? []                (tftp-* , pool-?)\n"
            "\n"
            "examples:\n"
            "  ./dev/test-dhcp.py                  # run all tests\n"
            "  ./dev/test-dhcp.py --list           # list test names\n"
            "  ./dev/test-dhcp.py tftp             # run the whole tftp group\n"
            "  ./dev/test-dhcp.py tftp-x64 static  # one test plus the static group\n"
            "  ./dev/test-dhcp.py 'pool-*'         # glob (quote to protect from the shell)\n"
        ),
    )
    parser.add_argument(
        "tests", nargs="*", metavar="TEST",
        help="test(s) to run: exact name, partial/group token, or glob "
             "(see 'test selection' below); omit to run all",
    )
    parser.add_argument(
        "-l", "--list", action="store_true",
        help="list available tests and exit",
    )
    parser.add_argument(
        "--no-setup", action="store_true",
        help="skip pod-ready wait and veth routing setup",
    )
    args = parser.parse_args()

    if args.list:
        print("Available tests:")
        for name, (desc, _) in TESTS.items():
            print(f"  {name:<14} {desc}")
        print()
        print("Select by: exact name (options), partial/group token (tftp), "
              "or glob ('tftp-*').")
        print("Omit all args to run every test. See --help for examples.")
        sys.exit(0)

    if args.tests:
        selected = []
        for pattern in args.tests:
            if pattern in TESTS:                              # exact name wins
                matches = [pattern]
            elif any(c in pattern for c in "*?["):            # explicit glob
                matches = fnmatch.filter(TESTS, pattern)
            else:                                             # partial / substring
                matches = [n for n in TESTS if pattern in n]
            if not matches:
                parser.error(f"no test matches {pattern!r} (run --list to see options)")
            for name in matches:  # keep TESTS order within a pattern, de-dup across patterns
                if name not in selected:
                    selected.append(name)
    else:
        selected = list(TESTS)

    if not args.no_setup:
        wait_for_pod()
        print()
        setup_routing()

    for name in selected:
        desc, fn = TESTS[name]
        print()
        print(f"==> [{name}]")
        fn()

    print_leases()
    print()
    if _failed == 0:
        print(f"\033[32m==> Results: {_passed} passed, {_failed} failed\033[0m")
    else:
        print(f"\033[31m==> Results: {_passed} passed, {_failed} failed\033[0m")
    sys.exit(0 if _failed == 0 else 1)


if __name__ == "__main__":
    main()
