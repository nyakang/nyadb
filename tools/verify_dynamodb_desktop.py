"""Owned X11 component acceptance against a still-running official Local fixture."""
import json, os, pathlib, subprocess, time
ROOT=pathlib.Path(__file__).resolve().parents[1]
out=pathlib.Path(os.environ['NYADB_DYNAMODB_DESKTOP_OUT']);out.mkdir(exist_ok=False)
binary=out/'workspace'
subprocess.run(['go','build','-o',str(binary),'./tools/dynamodb_workspace_fixture'],cwd=ROOT,check=True,env={**os.environ,'GOWORK':'off'})
processes=[];logs=[];accepted=[]
def spawn(args,env,name):
 log=(out/(name+'.log')).open('w');logs.append(log)
 p=subprocess.Popen(args,env=env,stdout=log,stderr=subprocess.STDOUT);processes.append(p);return p

def wait(fn,seconds=30):
 deadline=time.monotonic()+seconds
 while time.monotonic()<deadline:
  try:
   v=fn()
   if v:return v
  except (OSError,ValueError,KeyError):pass
  time.sleep(.1)
 raise RuntimeError('desktop condition timed out')
try:
 readfd,writefd=os.pipe()
 log=(out/'xvfb.log').open('w');logs.append(log)
 xvfb=subprocess.Popen(['Xvfb','-displayfd',str(writefd),'-screen','0','1440x1000x24','-nolisten','tcp'],pass_fds=(writefd,),stdout=log,stderr=subprocess.STDOUT);processes.append(xvfb);os.close(writefd)
 with os.fdopen(readfd)as reader:display=':'+reader.readline().strip()
 env={**os.environ,'DISPLAY':display,'GOWORK':'off'}
 spawn(['openbox'],env,'openbox')
 for language in ['en','zh-Hans']:
  root=out/language;root.mkdir();(root/'.owned').touch()
  for name in ['config','runtime','cache']:(root/name).mkdir(mode=0o700)
  appenv={**env,'XDG_CONFIG_HOME':str(root/'config'),'XDG_RUNTIME_DIR':str(root/'runtime'),'XDG_CACHE_HOME':str(root/'cache'),'NYADB_DYNAMODB_DESKTOP':str(root),'NYADB_DYNAMODB_DESKTOP_LOCALE':language}
  app=spawn([str(binary)],appenv,'app-'+language)
  def status():return json.loads((root/'status.json').read_text())
  def xd(*args):return subprocess.check_output(['xdotool',*map(str,args)],env=env,text=True)
  def command(value):
   (root/'command').write_text(value);return wait(lambda:status() if status()['command']==value else None)
  wait(lambda:(root/'status.json').exists() and not status()['busy'])
  window=wait(lambda:xd('search','--name','^NyaDB DynamoDB owned '+language+'$').strip())
  xd('windowactivate','--sync',window)
  def click(x,y):xd('mousemove','--window',window,x,y,'click',1);time.sleep(.4)
  def capture(name):
   time.sleep(.3);subprocess.run(['import','-window',window,str(root/(name+'.png'))],env=env,check=True)
   (root/(name+'.json')).write_text(json.dumps(status(),ensure_ascii=False,indent=2))
  capture('ready');click(45,15)
  wait(lambda:not status()['busy'] and status()['result'] is not None)
  capture('uncertain')
  original=status()['result']['NativeJSON']
  receipt=json.loads(original)
  assert status()['writes']==1 and status()['recovery'] and receipt['Unknown']['WriteOutcomeUnknown']
  assert json.loads((root/'native-write.json').read_text())['status']==200
  def receipt_actions(stage):
   expected=status()['result']['NativeJSON']
   click(880 if language=='en' else 1020,430)
   capture(stage+'-receipt')
   click(330 if language=='en' else 305,607)
   clipboard=subprocess.check_output(['xclip','-selection','clipboard','-o'],env=env).decode()
   assert clipboard==expected,'native clipboard differs from complete original receipt'
   (root/(stage+'-clipboard.json')).write_text(clipboard)
   export=root/'export.json'
   if export.exists():export.unlink()
   click(490 if language=='en' else 405,607)
   wait(lambda:export.exists() and export.read_text()==expected)
   export.rename(root/(stage+'-export.json'))
   click(628 if language=='en' else 490,607)
  receipt_actions('uncertain')
  command('draft');draft=status()['text'];assert '_replay' in draft
  command('disconnect');capture('disconnected')
  assert status()['text']==draft and status()['result']['NativeJSON']==original and not status()['connected']
  command('reconnect')
  assert status()['recovery'] and status()['writes']==1
  click(450 if language=='en' else 300,67)
  wait(lambda:not status()['recovery'] and not status()['busy'])
  capture('recovered')
  assert status()['text']==draft and status()['result']['NativeJSON']==original and status()['writes']==1
  command('read');click(45,15)
  wait(lambda:not status()['busy'] and status()['result']['NativeJSON']!=original)
  capture('read');after=json.loads(status()['result']['NativeJSON'])
  assert not status()['error'] and after['Unknown']==receipt['Unknown'] and status()['writes']==1
  cells={col['Name']:value for col,value in zip(status()['result']['Sets'][0]['Columns'],status()['result']['Sets'][0]['Rows'][0])}
  assert cells['sk']['text']=='9007199254740993' and cells['_id']['text']=='real user id'
  receipt_actions('read')
  command('draft');click(45,15)
  wait(lambda:not status()['busy'] and status()['error'])
  capture('blocked')
  assert status()['writes']==1 and status()['result']['Steps'][0]['State']=='not_started' and json.loads(status()['result']['NativeJSON'])['Unknown']==receipt['Unknown']
  receipt_actions('blocked')
  xd('windowsize',window,900,700);time.sleep(.5);capture('blocked-900')
  accepted.append({'language':language,'native_desktop':True,'writes':status()['writes'],'original_unknown_retained':True,'exact_clipboard_and_export':True,'recovery_no_replay':True,'later_read_exact_types':True,'next_write_blocked':True,'screenshots':sorted(p.name for p in root.glob('*.png'))})
  command('quit');app.wait(timeout=20)
 (out/'verification.json').write_text(json.dumps({'status':'passed','native_desktop':True,'public_entry':False,'languages':accepted},indent=2))
finally:
 for p in reversed(processes):
  if p.poll()is None:
   p.terminate()
   try:p.wait(timeout=10)
   except subprocess.TimeoutExpired:p.kill();p.wait()
 for log in logs:log.close()

assert all(p.poll() is not None for p in processes)
v=json.loads((out/'verification.json').read_text());v['owned_processes_stopped']=True;(out/'verification.json').write_text(json.dumps(v,indent=2))
