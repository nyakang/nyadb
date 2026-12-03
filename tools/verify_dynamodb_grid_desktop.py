"""Exercise production shared-grid controls on an owned X11 DynamoDB fixture."""
import base64, json, os, pathlib, subprocess, time
ROOT=pathlib.Path(__file__).resolve().parents[1]
out=pathlib.Path(os.environ['NYADB_DYNAMODB_GRID_DESKTOP_OUT']);out.mkdir(exist_ok=False)
binary=out/'grid'
subprocess.run(['go','build','-o',str(binary),'./tools/dynamodb_grid_fixture'],cwd=ROOT,check=True,env={**os.environ,'GOWORK':'off'})
processes=[];logs=[];accepted=[]
def spawn(args,env,name):
 log=(out/(name+'.log')).open('w');logs.append(log);p=subprocess.Popen(args,env=env,stdout=log,stderr=subprocess.STDOUT);processes.append(p);return p

def wait(fn,seconds=40):
 deadline=time.monotonic()+seconds
 while time.monotonic()<deadline:
  try:
   value=fn()
   if value:return value
  except (OSError,ValueError,KeyError,subprocess.CalledProcessError,subprocess.TimeoutExpired):pass
  time.sleep(.1)
 raise RuntimeError('native grid condition timed out')
try:
 readfd,writefd=os.pipe();log=(out/'xvfb.log').open('w');logs.append(log)
 xvfb=subprocess.Popen(['Xvfb','-displayfd',str(writefd),'-screen','0','1600x1100x24','-nolisten','tcp'],pass_fds=(writefd,),stdout=log,stderr=subprocess.STDOUT);processes.append(xvfb);os.close(writefd)
 with os.fdopen(readfd)as reader:display=':'+reader.readline().strip()
 env={**os.environ,'DISPLAY':display,'GOWORK':'off'};spawn(['openbox'],env,'openbox')
 for language in ['en','zh-Hans']:
  root=out/language;root.mkdir();(root/'.owned').touch()
  for name in ['config','runtime','cache']:(root/name).mkdir(mode=0o700)
  appenv={**env,'XDG_CONFIG_HOME':str(root/'config'),'XDG_RUNTIME_DIR':str(root/'runtime'),'XDG_CACHE_HOME':str(root/'cache'),'NYADB_DYNAMODB_GRID_DESKTOP':str(root),'NYADB_DYNAMODB_DESKTOP_LOCALE':language}
  app=spawn([str(binary)],appenv,'app-'+language)
  def status():return json.loads((root/'status.json').read_text())
  def xd(*args):return subprocess.check_output(['xdotool',*map(str,args)],env=env,text=True)
  def clipboard_text():return subprocess.check_output(['xclip','-selection','clipboard','-o'],env=env,timeout=5).decode()
  wait(lambda:(root/'status.json').exists()and not status()['busy']and status()['page']is not None)
  window=wait(lambda:xd('search','--name','^NyaDB DynamoDB grid '+language+'$').strip());xd('windowactivate','--sync',window)
  def click(x,y):xd('mousemove','--window',window,x,y,'click',1);time.sleep(.4)
  def capture(name):
   time.sleep(.3);subprocess.run(['import','-window',window,str(root/(name+'.png'))],env=env,check=True);(root/(name+'.json')).write_text(json.dumps(status(),ensure_ascii=False,indent=2))
  capture('ready')
  assert len(status()['page']['Rows'])==100 and status()['page']['HasMore']
  click(280 if language=='en' else 265,15);capture('selector')
  def paste(value):
   subprocess.run(['xclip','-selection','clipboard'],input=value.encode(),env=env,check=True);xd('key','ctrl+a');xd('key','ctrl+v');time.sleep(.3)
  def apply(value):
   previous=status()['page']['CompletedAt'];click(300,100);paste(value);click(95,184)
   wait(lambda:not status()['busy']and status()['page']['CompletedAt']!=previous)
   assert not status()['error']
  apply('{"filter":{"pk":"page182"},"sort":{"sk":1}}');capture('applied')
  click(1000 if language=='en' else 1020,855);wait(lambda:not status()['busy']and status()['offset']==100);capture('next')
  assert len(status()['page']['Rows'])==4 and '"sk":101' in status()['page']['Rows'][0][0]['Text']
  click(830 if language=='en' else 840,855);wait(lambda:not status()['busy']and status()['offset']==0);capture('back')
  assert '"sk":1' in status()['page']['Rows'][0][0]['Text']
  apply('{"filter":{"pk":"page182","keep":true}}');capture('filtered')
  assert len(status()['page']['Rows'])==1 and '"sk":4' in status()['page']['Rows'][0][0]['Text']
  click(1210 if language=='en' else 1180,56);wait(lambda:status()['count']==104 and not status()['count_busy']);capture('count')
  click(1240,415 if language=='en' else 400)
  def complete_count_clipboard():
   raw=clipboard_text();native_count=json.loads(raw)
   counts=[json.loads(base64.b64decode(r['Body']))['Count']for r in native_count['Requests']if r['Request']['Operation']=='Scan']
   return raw if sum(counts)==104 and native_count['Object']['Name']=='grid182desktop' else None
  count_receipt=wait(complete_count_clipboard)
  (root/'count-clipboard.json').write_text(count_receipt)
  click(1320 if language=='en' else 1260,56)
  wait(lambda:status()['filtered_count'] is not None and not status()['filtered_count_busy'])
  assert status()['filtered_count']['Count']['Value']==1 and status()['filtered_count_current'] and not status()['filtered_count_error']
  capture('filtered-count')
  original_count=status()['filtered_count']
  click(1270,600 if language=='en' else 595);capture('filter-count-receipt')
  click(440 if language=='en' else 405,617 if language=='en' else 620)
  wait(lambda:json.loads(clipboard_text())==original_count)
  count_clipboard=clipboard_text();(root/'filtered-count-clipboard.json').write_text(count_clipboard)
  click(610 if language=='en' else 510,617 if language=='en' else 620)
  count_dialog=wait(lambda:xd('getactivewindow').strip() if xd('getactivewindow').strip()!=window else None)
  time.sleep(.5);subprocess.run(['import','-window',count_dialog,str(root/'filtered-count-save-dialog.png')],env=env,check=True)
  count_export=root/'filtered-count-export.json';xd('key','ctrl+l');xd('key','ctrl+a');xd('type','--clearmodifiers','--delay','0',str(count_export));xd('key','Return');time.sleep(.6)
  if not count_export.exists():xd('key','Return')
  wait(lambda:count_export.exists()and count_export.read_text()==count_clipboard);xd('windowactivate','--sync',window);capture('filtered-count-exported')
  click(730 if language=='en' else 590,617 if language=='en' else 620)

  apply('{"filter":{"pk":"page182"},"sort":{"sk":1}}')
  assert not status()['filtered_count_current'] and status()['filtered_count']['Count']['Value']==1
  capture('previous-filter-count')
  click(350,320);click(1210 if language=='en' else 1190,20);capture('field')
  assert status()['field_mode']
  click(1180,56);wait(lambda:not status()['chunk_busy']and status()['chunk_next']==1024)
  assert len(status()['chunk'])==1024 and status()['chunk']==status()['page']['Rows'][0][1]['Text']
  capture('field-first');first_chunk=status()['chunk']
  click(1180,56);wait(lambda:not status()['chunk_busy']and status()['chunk_next']==2048)
  assert len(status()['chunk'])==1024 and status()['chunk']!=first_chunk and not status()['chunk_error']
  click(1235,56)
  expected_chunk=status()['chunk'];wait(lambda:clipboard_text()==expected_chunk);clipboard=clipboard_text()
  assert clipboard==expected_chunk;(root/'field-chunk.txt').write_text(clipboard);capture('field-second')
  original=status()['page']['NativeReadJSON'];click(550,232);capture('receipt')
  click(440 if language=='en' else 405,617 if language=='en' else 620)
  wait(lambda:clipboard_text()==original);clipboard=clipboard_text()
  assert clipboard==original; (root/'read-clipboard.json').write_text(clipboard)
  click(610 if language=='en' else 510,617 if language=='en' else 620)
  dialog=wait(lambda:xd('getactivewindow').strip() if xd('getactivewindow').strip()!=window else None)
  time.sleep(.5)
  subprocess.run(['import','-window',dialog,str(root/'save-dialog.png')],env=env,check=True)
  export=root/'read-export.json';xd('key','ctrl+l');xd('key','ctrl+a');xd('type','--clearmodifiers','--delay','0',str(export));xd('key','Return');time.sleep(.6)
  if not export.exists():xd('key','Return')
  wait(lambda:export.exists()and export.read_text()==original);xd('windowactivate','--sync',window);capture('exported')
  click(730 if language=='en' else 590,617 if language=='en' else 620)
  click(1140 if language=='en' else 1130,20)
  for width,height in [(900,700),(720,600)]:
   xd('windowsize',window,width,height);time.sleep(.5)
   apply('{"filter":{"pk":"page182","keep":true}}')
   assert len(status()['page']['Rows'])==1 and status()['count']==104
   assert status()['filtered_count_current'] and status()['filtered_count']['Count']['Value']==1
   capture('filtered-'+str(width))
   xd('mousemove','--window',window,width-100,height-150,'click','--repeat','5','5');capture('filtered-count-'+str(width))
  accepted.append({'language':language,'native_desktop':True,'native_apply_next_back_filter':True,'whole_table_count':True,'captured_filter_count':True,'old_filter_count_retained':True,'filtered_count_clipboard_and_native_save':True,'count_receipt_native_scan':True,'bounded_field_chunks_and_clipboard':True,'complete_receipt_clipboard_and_native_save_dialog':True,'constrained_widths':[900,720],'screenshots':sorted(p.name for p in root.glob('*.png'))})

  (root/'command').write_text('quit');app.wait(timeout=20)
 (out/'verification.json').write_text(json.dumps({'status':'passed','native_desktop':True,'accepted':True,'languages':accepted},indent=2))

finally:
 if 'window' in locals() and 'app' in locals() and app.poll() is None:
  try:
   capture('last-state');(root/'last-clipboard.txt').write_text(clipboard_text())
  except Exception:pass
 for p in reversed(processes):
  if p.poll()is None:
   p.terminate()
   try:p.wait(timeout=10)
   except subprocess.TimeoutExpired:p.kill();p.wait()
 for log in logs:log.close()

assert all(p.poll()is not None for p in processes)
v=json.loads((out/'verification.json').read_text());v['owned_processes_stopped']=True;(out/'verification.json').write_text(json.dumps(v,indent=2))
