"""SSH and SFTP test server for net/ssh and net/sftp (see README.md).

usage: sshd.py KEYDIR PORT [KEX [CIPHERS [MACS [HOSTKEY [REKEY_BYTES]]]]]

Keys are created in KEYDIR on the first run and reused afterwards. Empty
arguments keep the server's defaults. HOSTKEY is host_ed, host_rsa or
host_ec. Users: u_ed, u_rsa, u_ec256, u_ec384, u_ec521 (public key),
pw / hunter2 (password), kbd / 1234 (keyboard-interactive).
"""
import asyncio, asyncssh, sys, os
D=sys.argv[1]
del sys.argv[1]
os.makedirs(D+'/root', exist_ok=True)
def gen(name, alg, **kw):
    if os.path.exists(f'{D}/{name}'): return asyncssh.read_private_key(f'{D}/{name}')
    k=asyncssh.generate_private_key(alg, **kw)
    k.write_private_key(f'{D}/{name}'); k.write_public_key(f'{D}/{name}.pub')
    return k
hostkeys=[gen('host_ed','ssh-ed25519'), gen('host_rsa','ssh-rsa',key_size=2048), gen('host_ec','ecdsa-sha2-nistp256')]
users={}
for name,alg,kw in [('u_ed','ssh-ed25519',{}),('u_rsa','ssh-rsa',{'key_size':2048}),('u_ec256','ecdsa-sha2-nistp256',{}),('u_ec384','ecdsa-sha2-nistp384',{}),('u_ec521','ecdsa-sha2-nistp521',{})]:
    ex=os.path.exists(f'{D}/{name}')
    k=gen(name,alg,**kw); users[name]=k
    if ex: continue
    k.write_private_key(f'{D}/{name}.enc', passphrase='secret')
    k.write_private_key(f'{D}/{name}.pkcs8', 'pkcs8-pem')
    k.write_private_key(f'{D}/{name}.pkcs8enc', 'pkcs8-pem', passphrase='secret')
    if alg!='ssh-ed25519':
        k.write_private_key(f'{D}/{name}.pkcs1', 'pkcs1-pem')
        k.write_private_key(f'{D}/{name}.pkcs1enc', 'pkcs1-pem', passphrase='secret')
class S(asyncssh.SSHServer):
    def begin_auth(self, username): return True
    def password_auth_supported(self): return True
    def validate_password(self, u, p): return u=='pw' and p=='hunter2'
    def public_key_auth_supported(self): return True
    def validate_public_key(self, u, key):
        return u in users and key == users[u].convert_to_public()
    def kbdint_auth_supported(self): return True
    def get_kbdint_challenge(self, u, lang, sub): return ('title','instr','en',[('Code: ', False)]) if u=='kbd' else False
    def validate_kbdint_response(self, u, r): return list(r)==['1234']
async def handle(proc):
    cmd=proc.command or ''
    if cmd.startswith('echo '):
        proc.stdout.write(cmd[5:]+'\n'); proc.exit(0)
    elif cmd=='cat':
        data=await proc.stdin.read()
        proc.stdout.write(data); proc.exit(0)
    elif cmd.startswith('big '):
        n=int(cmd[4:]); chunk=bytes(range(256))*64
        proc.stdout.channel.set_encoding(None)
        s=0
        while s<n:
            m=min(len(chunk), n-s); proc.stdout.write(chunk[:m]); s+=m
            await proc.stdout.drain()
        proc.stderr.write(b'done\n'); proc.exit(7)
    else:
        proc.stderr.write('unknown\n'); proc.exit(127)
async def main():
    port=int(sys.argv[1])
    kw={}
    if len(sys.argv)>2 and sys.argv[2]: kw['kex_algs']=sys.argv[2].split(',')
    if len(sys.argv)>3 and sys.argv[3]: kw['encryption_algs']=sys.argv[3].split(',')
    if len(sys.argv)>4 and sys.argv[4]: kw['mac_algs']=sys.argv[4].split(',')
    if len(sys.argv)>5 and sys.argv[5]: kw['server_host_keys']=[f'{D}/'+sys.argv[5]]
    else: kw['server_host_keys']=[f'{D}/host_ed',f'{D}/host_rsa',f'{D}/host_ec']
    if len(sys.argv)>6 and sys.argv[6]: kw['rekey_bytes']=int(sys.argv[6])
    await asyncssh.create_server(S, '127.0.0.1', port, process_factory=handle, sftp_factory=lambda chan: asyncssh.SFTPServer(chan, chroot=D+'/root'), **kw)
    await asyncio.Future()
asyncio.run(main())
