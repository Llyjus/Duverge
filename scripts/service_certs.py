"""Generate isolated local Compose credentials once. Requires OpenSSL 3+."""
import shutil
import subprocess
import tempfile
from pathlib import Path


def generate(root):
    root.mkdir(mode=0o700, exist_ok=False)
    (root / '.gitignore').write_text('*\n')
    with tempfile.TemporaryDirectory(dir=root) as temp:
        def run(*args):
            subprocess.run(['openssl', *args], cwd=temp, check=True)

        for role in ('client', 'server'):
            run('req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256',
                '-nodes', '-days', '730', '-subj', '/CN=Duverge-' + role,
                '-addext', 'basicConstraints=critical,CA:TRUE',
                '-keyout', role + '.key', '-out', role + '.crt')
        for name in ('gateway', 'room', 'game', 'userdata'):
            role, peer = ('client', 'server') if name == 'gateway' else ('server', 'client')
            dest = root / name
            dest.mkdir(mode=0o700)
            run('req', '-new', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256',
                '-nodes', '-subj', '/CN=' + name, '-keyout', str(dest / 'key.pem'), '-out', 'leaf.csr')
            (Path(temp) / 'ext').write_text(
                f'basicConstraints=critical,CA:FALSE\nsubjectAltName=DNS:{name}\nextendedKeyUsage={role}Auth\n')
            run('x509', '-req', '-in', 'leaf.csr', '-CA', role + '.crt', '-CAkey', role + '.key',
                '-CAcreateserial', '-days', '365', '-extfile', 'ext', '-out', str(dest / 'cert.pem'))
            shutil.copyfile(Path(temp) / (peer + '.crt'), dest / 'ca.pem')


if __name__ == '__main__':
    generate(Path(__file__).resolve().parents[1] / '.duverge-tls')
