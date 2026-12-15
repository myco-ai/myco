#!/usr/bin/env python3
"""Install private APNs configuration over SSH stdin, then verify or roll back.

All private inputs are read from files selected by environment variables. The
command line contains only --dry-run; no credential or identifier values.
"""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import subprocess
import sys


REMOTE = r'''
import base64,fcntl,json,os,pathlib,re,subprocess,sys,tempfile,time,urllib.request

def main():
    data=json.load(sys.stdin)
    service=data['service']
    if os.geteuid()!=0 or not re.fullmatch(r'[A-Za-z0-9_.@-]+\.service',service):
        raise RuntimeError('preflight')
    health=data['health_url']
    def read_health():
        with urllib.request.urlopen(health,timeout=5) as r:
            return json.loads(r.read(8192))
    initial=read_health()
    if not initial.get('ios_push'):
        raise RuntimeError('upgrade_required')
    with open('/run/lock/myco-apns-install.lock','a') as lock:
        fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
        version=subprocess.check_output(['systemctl','--version'],text=True,stderr=subprocess.DEVNULL)
        match=re.match(r'systemd (\d+)',version)
        if not match or int(match.group(1))<251:
            raise RuntimeError('systemd_credentials_required')
        directory=pathlib.Path('/etc/myco/apns')
        dropdir=pathlib.Path('/etc/systemd/system')/(service+'.d')
        if directory.is_symlink() or dropdir.is_symlink():
            raise RuntimeError('unsafe_path')
        previous_directory=None
        if directory.exists():
            st=directory.stat();previous_directory=(st.st_mode&0o777,st.st_uid,st.st_gid)
        dropdir_existed=dropdir.exists()
        paths=[directory/'auth.p8',directory/'provider.env',dropdir/'50-apns.conf']
        before={}
        for p in paths:
            if p.is_symlink():raise RuntimeError('unsafe_path')
            if p.exists():
                st=p.stat();before[p]=(p.read_bytes(),st.st_mode&0o777,st.st_uid,st.st_gid)
            else:before[p]=None
        def write(p,body,mode,uid=0,gid=0):
            fd,name=tempfile.mkstemp(prefix='.apns-',dir=p.parent)
            try:
                os.fchmod(fd,mode);os.fchown(fd,uid,gid)
                with os.fdopen(fd,'wb') as f:
                    f.write(body);f.flush();os.fsync(f.fileno())
                os.replace(name,p)
            finally:
                if os.path.exists(name):os.unlink(name)
        def restart():
            subprocess.run(['systemctl','daemon-reload'],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=30)
            subprocess.run(['systemctl','restart',service],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=90)
        try:
            directory.mkdir(parents=True,exist_ok=True)
            os.chown(directory,0,0);os.chmod(directory,0o700)
            dropdir.mkdir(mode=0o755,exist_ok=True)
            # PID 1 reads the root-only source and gives the service its own
            # read-only copy. No dynamic UID/GID is persisted in file ownership.
            write(paths[0],base64.b64decode(data['key'],validate=True),0o600)
            env=('MYCO_APNS_KEY_ID='+data['key_id']+'\nMYCO_APNS_TEAM_ID='+data['team_id']+'\nMYCO_APNS_TOPIC='+data['topic']+'\n').encode()
            write(paths[1],env,0o600)
            write(paths[2],('[Service]\nEnvironmentFile='+str(paths[1])+'\nLoadCredential=apns.p8:'+str(paths[0])+'\nEnvironment=MYCO_APNS_KEY_FILE=%d/apns.p8\n').encode(),0o644)
            restart()
            for _ in range(20):
                try:
                    h=read_health()
                    active=subprocess.run(['systemctl','is-active','--quiet',service],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode==0
                    if active and h.get('ok') and h.get('ios_push') and h.get('push_configured'):
                        print(json.dumps({'installed':True,'service_active':True,'push_configured':True}))
                        return
                except Exception:pass
                time.sleep(1)
            raise RuntimeError('health_failed')
        except Exception:
            restored=True
            try:
                for p,old in before.items():
                    if old is None:p.unlink(missing_ok=True)
                    else:write(p,*old)
                if previous_directory is not None:
                    mode,uid,gid=previous_directory
                    os.chown(directory,uid,gid);os.chmod(directory,mode)
                else:
                    try:directory.rmdir()
                    except OSError:pass
                if not dropdir_existed:
                    try:dropdir.rmdir()
                    except OSError:pass
                restart()
            except Exception:restored=False
            print(json.dumps({'installed':False,'rolled_back':restored}))
            sys.exit(1)
try:main()
except Exception:
    print(json.dumps({'installed':False,'error':'preflight_or_install_failed'}))
    sys.exit(1)
'''


def load_input(config_path):
    """Return private input without echoing paths, contents, or parse errors."""
    cfg = json.loads(Path(config_path).read_text())
    if not isinstance(cfg, dict):
        raise ValueError()
    if not re.fullmatch(r"[A-Za-z0-9_.@:-]+", cfg.get("host", "")) or cfg["host"].startswith("-"):
        raise ValueError()
    for name in ("key_id", "team_id"):
        if not re.fullmatch(r"[A-Za-z0-9]{10}", cfg.get(name, "")):
            raise ValueError()
    if not re.fullmatch(r"[A-Za-z0-9_.-]{1,200}", cfg.get("topic", "")):
        raise ValueError()
    cfg.setdefault("service", "myco-hub.service")
    if not re.fullmatch(r"[A-Za-z0-9_.@-]+\.service", cfg["service"]):
        raise ValueError()
    cfg.setdefault("health_url", "http://127.0.0.1:7777/v1/health")
    # Verification is local to the remote host. No credentials or proxy/DNS
    # changes are needed, and credentials must never enter the health URL.
    if not re.fullmatch(r"http://127\.0\.0\.1:[0-9]{1,5}/(?:w/[A-Za-z0-9_.-]+/)?v1/health", cfg["health_url"]):
        raise ValueError()
    key_path = Path(cfg.pop("key_file")).expanduser()
    key = key_path.read_bytes()
    if len(key) > 16384 or not key.startswith(b"-----BEGIN PRIVATE KEY-----"):
        raise ValueError()
    cfg["key"] = base64.b64encode(key).decode("ascii")
    return cfg, key_path


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dry-run", action="store_true", help="Validate local private inputs; do not connect or change files")
    args = parser.parse_args()
    path = os.environ.get("MYCO_APNS_INSTALL_CONFIG_FILE", "")
    try:
        cfg, key_path = load_input(path)
    except Exception:
        print("APNs installation input is missing or invalid; no private values were printed.", file=sys.stderr)
        return 2
    if args.dry_run:
        print("Private inputs validated. No connection, installation, or restart performed.")
        return 0
    # Tighten the downloaded files automatically, without an extra manual step.
    try:
        os.chmod(path, 0o600)
        os.chmod(key_path, 0o600)
    except Exception:
        # Downloaded key filenames may themselves contain an account key ID.
        # Do not allow a filesystem traceback to reveal that identifier.
        print("Cannot secure private input files; nothing was installed.", file=sys.stderr)
        return 2
    host = cfg.pop("host")
    # Remote Python code is public and static; all private data travels over
    # SSH stdin. Neither p8 bytes nor account identifiers enter process argv.
    import shlex
    python = "python3 -c " + shlex.quote(REMOTE)
    command = 'if [ "$(id -u)" = 0 ]; then exec ' + python + "; else exec sudo -n " + python + "; fi"
    try:
        result = subprocess.run(["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "--", host, command],
                                input=json.dumps(cfg).encode(), stdout=subprocess.PIPE,
                                stderr=subprocess.PIPE, timeout=420)
        status = json.loads(result.stdout)
    except Exception:
        print("Installation status is unconfirmed; check the Hub before retrying. No private output was printed.", file=sys.stderr)
        return 1
    if result.returncode or not status.get("installed"):
        rolled_back = status.get("rolled_back")
        print("Installation failed; previous configuration restored." if rolled_back else
              "Installation failed or is unconfirmed; check the Hub service before retrying.", file=sys.stderr)
        return 1
    print("APNs configuration installed; Hub service active and push configuration verified.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
