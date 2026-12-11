import argparse
import os
from pathlib import Path
import pwd
import resource
import secrets
import signal
import socket
import socketserver
import struct
import threading
import subprocess
import tempfile
import time

class LostRenameReply(socketserver.BaseRequestHandler):
    """Relay SMB2 packets and close one session after the server accepts a rename."""
    name = "full-00000000000000000000000000000001.rff".encode("utf-16-le")

    @staticmethod
    def receive(sock):
        header = LostRenameReply.read_exact(sock, 4)
        if not header:
            return b""
        size = int.from_bytes(header, "big")
        if not 0 < size <= 16 * 1024 * 1024:
            raise OSError("invalid test relay framing")
        body = LostRenameReply.read_exact(sock, size)
        return header + body if body else b""

    @staticmethod
    def read_exact(sock, size):
        data = bytearray()
        while len(data) < size:
            part = sock.recv(size - len(data))
            if not part:
                return b""
            data.extend(part)
        return bytes(data)

    @staticmethod
    def commands(packet):
        offset = 4
        while offset + 64 <= len(packet) and packet[offset:offset+4] == b"\xfeSMB":
            status, command, _, _, following, message = struct.unpack_from("<IHHIIQ", packet, offset+8)
            yield command, status, message
            if following < 64:
                break
            offset += following

    def handle(self):
        target = set()
        with socket.create_connection(("127.0.0.1", 14455), timeout=5) as upstream:
            upstream.settimeout(None)

            def requests():
                try:
                    while packet := self.receive(self.request):
                        if self.name in packet:
                            target.update(message for command, _, message in self.commands(packet) if command == 17)
                        upstream.sendall(packet)
                except OSError:
                    pass
                finally:
                    try:
                        upstream.shutdown(socket.SHUT_WR)
                    except OSError:
                        pass

            thread = threading.Thread(target=requests, daemon=True)
            thread.start()
            try:
                while packet := self.receive(upstream):
                    matched = any(command == 17 and status == 0 and message in target
                                  for command, status, message in self.commands(packet))
                    with self.server.fault_lock:
                        drop = matched and not self.server.dropped
                        self.server.dropped |= drop
                    if drop:
                        break
                    self.request.sendall(packet)
            except OSError:
                pass
            finally:
                try:
                    self.request.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass
                thread.join(timeout=2)

class Relay(socketserver.ThreadingTCPServer):
    daemon_threads = True
    allow_reuse_address = True


parser = argparse.ArgumentParser(description="Run the real Admin SMB test against isolated local Samba")
parser.add_argument("binary", type=Path)
parser.add_argument("dialect", choices=("SMB2_02", "SMB3_11", "NT1"))
parser.add_argument("--require-encryption", action="store_true")
parser.add_argument("--read-only", action="store_true")
parser.add_argument("--map-unknown-to-guest", action="store_true")
parser.add_argument("--lose-rename-reply", action="store_true")
parser.add_argument("--limit-file-size", action="store_true")
args = parser.parse_args()
if args.require_encryption and args.dialect != "SMB3_11":
    parser.error("--require-encryption requires SMB3_11")
if args.lose_rename_reply and args.dialect != "SMB2_02":
    parser.error("--lose-rename-reply requires visible SMB2_02 packets")
dialect = args.dialect
uid=pwd.getpwnam("nobody")
with tempfile.TemporaryDirectory(prefix="rf-smb-loopback-") as dirname:
    root=Path(dirname)
    root.chmod(0o711)
    share=root/"share"
    share.mkdir(mode=0o700)
    os.chown(share,uid.pw_uid,uid.pw_gid)
    for name in ("private","lock","state","cache","pid"):
        (root/name).mkdir(mode=0o700)
    config=root/"smb.conf"
    config.write_text(f"""[global]
server role = standalone server
security = user
interfaces = 127.0.0.1
bind interfaces only = yes
smb ports = 14455
server min protocol = {dialect}
server max protocol = {dialect}
server signing = mandatory
smb encrypt = {"required" if args.require_encryption else "default"}
map to guest = {"Bad User" if args.map_unknown_to_guest else "Never"}
passdb backend = tdbsam:{root}/private/pass.tdb
private dir = {root}/private
lock directory = {root}/lock
state directory = {root}/state
cache directory = {root}/cache
pid directory = {root}/pid
ncalrpc dir = {root}/ncalrpc
log file = {root}/smbd.log
[probe]
path = {share}
read only = {"yes" if args.read_only else "no"}
{"guest ok = yes" if args.map_unknown_to_guest else "valid users = nobody"}
""")
    secret = secrets.token_hex(24)
    subprocess.run(["smbpasswd","-c",str(config),"-s","-a","nobody"],
                   input=(secret+"\n"+secret+"\n").encode(),stdout=subprocess.DEVNULL,check=True)
    with subprocess.Popen(["smbd","-F","--no-process-group","-d","3","-s",str(config)],
                          start_new_session=True,stdin=subprocess.PIPE,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as server:
        try:
            for _ in range(60):
                if server.poll() is not None:
                    raise RuntimeError(f"Samba exited: {server.returncode}\n{(root / 'smbd.log').read_text() if (root / 'smbd.log').exists() else 'No Samba log'}")
                try:
                    with socket.create_connection(("127.0.0.1",14455),timeout=0.25):
                        break
                except OSError:
                    time.sleep(0.1)
            else:
                raise RuntimeError("local Samba did not start")
            env = os.environ | {"RF_TEST_SAMBA_LOOPBACK": "1"}
            if args.limit_file_size:
                resource.prlimit(server.pid, resource.RLIMIT_FSIZE, (8 << 20, 8 << 20))
                env["RF_TEST_SAMBA_LIMITED_FILE"] = "1"
            if args.read_only or dialect == "NT1":
                env["RF_TEST_SAMBA_REFUSE"] = "1"

            command = [str(args.binary.resolve()), "-test.run=^TestNativeBackupSamba$", "-test.v"]
            if args.lose_rename_reply:
                with Relay(("127.0.0.1", 14456), LostRenameReply) as relay:
                    relay.fault_lock = threading.Lock()
                    relay.dropped = False
                    threading.Thread(target=relay.serve_forever, daemon=True).start()
                    try:
                        subprocess.run(command, input=secret.encode(), timeout=35, check=True,
                                       env=env | {"RF_TEST_SAMBA_LOST_REPLY": "1"})
                        if not relay.dropped:
                            raise RuntimeError("rename fault was not reached")
                    finally:
                        relay.shutdown()
            else:
                subprocess.run(command, input=secret.encode(), timeout=35, check=True, env=env)
            print("DIALECT="+dialect)
        finally:
            if server.poll() is None:
                os.killpg(server.pid,signal.SIGTERM)
                server.wait(timeout=5)
