#!/usr/bin/env python3
"""Send raw DHCP DISCOVER/REQUEST from a downstream netns client and parse replies."""
import os, random, socket, struct, sys, time

IFACE = "ctest0"
MAC = bytes.fromhex(open(f"/sys/class/net/{IFACE}/address").read().strip().replace(":", ""))
XID = random.getrandbits(32)
MAGIC = b"\x63\x82\x53\x63"

def cksum(data: bytes) -> int:
    if len(data) & 1:
        data += b"\x00"
    total = sum(struct.unpack("!%dH" % (len(data) // 2), data))
    while total >> 16:
        total = (total & 0xFFFF) + (total >> 16)
    return (~total) & 0xFFFF

def make_dhcp(msg_type, requested_ip=None, server_ip=None):
    opts = bytearray()
    opts += bytes([53, 1, msg_type])
    if requested_ip:
        opts += bytes([50, 4]) + socket.inet_aton(requested_ip)
    if server_ip:
        opts += bytes([54, 4]) + socket.inet_aton(server_ip)
    if msg_type == 1:
        opts += bytes([55, 6, 1, 3, 6, 15, 28, 51])
    opts += b"\xff"
    pkt = struct.pack("!BBBBIHH", 1, 1, 6, 0, XID, 0, 0x8000)
    pkt += b"\x00" * 16  # ciaddr, yiaddr, siaddr, giaddr
    pkt += MAC + b"\x00" * 10
    pkt += b"\x00" * 64   # sname
    pkt += b"\x00" * 128  # file
    pkt += MAGIC + bytes(opts)
    if len(pkt) < 300:
        pkt += b"\x00" * (300 - len(pkt))
    return pkt

def make_frame(dhcp: bytes) -> bytes:
    udp = struct.pack("!HHHH", 68, 67, 8 + len(dhcp), 0)
    ip_total = 20 + len(udp) + len(dhcp)
    ip = struct.pack("!BBHHHBBH4s4s", 0x45, 0, ip_total, random.getrandbits(16), 0, 64, 17, 0,
                     socket.inet_aton("0.0.0.0"), socket.inet_aton("255.255.255.255"))
    ip = ip[:10] + struct.pack("!H", cksum(ip)) + ip[12:]
    eth = b"\xff" * 6 + MAC + struct.pack("!H", 0x0800)
    return eth + ip + udp + dhcp

def parse_dhcp(frame: bytes):
    if len(frame) < 14 + 20 + 8 + 240 or frame[12:14] != b"\x08\x00":
        return None
    ip = frame[14:]
    if ip[9] != 17:
        return None
    ihl = (ip[0] & 0x0F) * 4
    udp = ip[ihl:]
    if len(udp) < 8:
        return None
    sport, dport = struct.unpack("!HH", udp[:4])
    if sport != 67 or dport != 68:
        return None
    d = udp[8:]
    if d[236:240] != MAGIC or d[4:8] != struct.pack("!I", XID):
        return None
    info = {
        "op": d[0], "xid": struct.unpack("!I", d[4:8])[0],
        "yiaddr": socket.inet_ntoa(d[16:20]),
        "src": socket.inet_ntoa(ip[12:16]), "dst": socket.inet_ntoa(ip[16:20]),
        "msg_type": None, "server": None, "router": None, "dns": None,
    }
    i = 240
    while i < len(d):
        code = d[i]
        if code == 0:
            i += 1; continue
        if code == 255:
            break
        if i + 1 >= len(d):
            break
        ln = d[i + 1]
        val = d[i + 2:i + 2 + ln]
        if code == 53 and ln == 1:
            info["msg_type"] = val[0]
        elif code == 54 and ln == 4:
            info["server"] = socket.inet_ntoa(val)
        elif code == 3 and ln >= 4:
            info["router"] = socket.inet_ntoa(val[:4])
        elif code == 6 and ln >= 4:
            info["dns"] = socket.inet_ntoa(val[:4])
        i += 2 + ln
    return info

TYPES = {1: "DISCOVER", 2: "OFFER", 3: "REQUEST", 5: "ACK", 6: "NAK"}

s = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x0003))
s.bind((IFACE, 0))
s.settimeout(1.0)
print(f"client {IFACE} mac {MAC.hex(':')} xid 0x{XID:08x}")

def send_and_wait(dhcp, wanted, label, timeout=8.0):
    frame = make_frame(dhcp)
    # flush pending
    while True:
        try: s.recv(4096)
        except socket.timeout: break
    s.send(frame)
    print(f"--> sent {label} ({len(frame)} bytes)")
    got = []
    end = time.time() + timeout
    while time.time() < end:
        try:
            f = s.recv(4096)
        except socket.timeout:
            continue
        info = parse_dhcp(f)
        if info:
            got.append(info)
            print("  <--", TYPES.get(info["msg_type"], info["msg_type"]), info)
            if info["msg_type"] == wanted:
                return info, got
    return None, got

offer, offers = send_and_wait(make_dhcp(1), 2, "DISCOVER")
if not offer:
    print("RESULT: NO_OFFER")
    sys.exit(2)
print(f"RESULT: OFFER count={len(offers)} yiaddr={offer['yiaddr']} server={offer['server']} router={offer['router']} dns={offer['dns']}")

ack, acks = send_and_wait(make_dhcp(3, requested_ip=offer["yiaddr"], server_ip=offer["server"]), 5, "REQUEST")
if not ack:
    print("RESULT: NO_ACK")
    sys.exit(3)
print(f"RESULT: ACK count={len(acks)} yiaddr={ack['yiaddr']} router={ack['router']} dns={ack['dns']}")
print("DHCP_TEST_OK")