"""Opt-in isolated Linux smoke test. No existing peers, workspaces or system routes."""
import os, socket, subprocess, sys, tempfile, time, json
from pathlib import Path
from contextlib import ExitStack

binary = str(Path(sys.argv[1]).resolve())
def address():
    with socket.socket() as s:
        s.bind(('127.0.0.1',0))
        return '127.0.0.1:'+str(s.getsockname()[1])

with tempfile.TemporaryDirectory() as tmp, ExitStack() as cleanup:
    base = Path(tmp)
    def env(name):
        return dict(os.environ, AGENT_CLI_X_HOME=str(base/(name+'-agent')), AGENT_CLI_X_FIREWALL='off',
                    XNET_HOME=str(base/name), AGENT_CLI_X_NO_UPDATE_CHECK='1')
    def call(name,*args,data=''):
        r=subprocess.run([binary,*args], env=env(name),input=data,text=True,capture_output=True,timeout=16)
        if r.returncode:
            raise RuntimeError(f'{args[0]} failed ({r.returncode}): {r.stderr[:300]}')
        return r.stdout.strip()
    def service(name,*args):
        proc=subprocess.Popen([binary,*args],env=env(name),stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,
                              stdin=subprocess.DEVNULL,start_new_session=True)
        def close():
            proc.terminate()
            try: proc.wait(timeout=4)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
        cleanup.callback(close)
        time.sleep(.2)
        assert proc.poll() is None
    def wait(name,predicate):
        for _ in range(120):
            s=json.loads(call(name,'status'))
            if predicate(s):return s
            time.sleep(.1)
        raise TimeoutError(str(s))
    ws=base/'transfer'
    ws.mkdir()
    addr=address()
    call('remote','ai','init','--listen',addr,'--workspace','work='+str(ws))
    cfg=base/'remote-agent/config.toml'
    token=next(l.split('"')[1] for l in cfg.read_text().splitlines() if l.startswith('token'))
    fp=call('remote','ai','fingerprint')
    service('remote','ai','serve','--foreground')
    # Always terminate the temporary foreground CLI child too, even on assertion failures.
    cleanup.callback(lambda:subprocess.run([binary,'ai','stop'],env=env('remote'),capture_output=True,timeout=10))
    call('a','ai','peer','add','office-pc',addr,'--token',token,'--fingerprint',fp)
    assert json.loads(call('a','ai','--json','peer','list'))[0]['name']=='office-pc'
    assert 'x-net-ok' in call('a','ai','--json','exec','office-pc','printf x-net-ok')
    (base/'report.txt').write_bytes(os.urandom(4096))
    call('a','ai','put','office-pc',str(base/'report.txt'),'work:report.txt')
    call('a','ai','get','office-pc','work:report.txt',str(base/'received.txt'))
    assert (base/'received.txt').read_bytes()==(base/'report.txt').read_bytes()
    print('PASS: paired peer, task, put/get')
    # A Hub started by an older service unit still passes -overlay.
    addr=address()
    args=['hub','-listen',addr,'-host',addr,'-overlay','10.88.0.0/30','-data',str(base/'hub.json')]
    assert call('hub',*args,'-admin-code').startswith('xna1.')
    service('hub',*args)
    service('a','daemon')
    state=wait('a',lambda s:True)
    assert not state['Mesh']['Running'] and state['Mesh']['Address']=='' and call('a','peers')=='[]'
    for retired in (['share','192.168.1.0/24'],['disconnect'],['ping']):
        assert subprocess.run([binary,*retired],env=env('a'),capture_output=True,timeout=6).returncode!=0
    print('PASS: idle client, Hub with retired flag, retired commands refused')
