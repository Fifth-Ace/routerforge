"""Browser acceptance against the real candidate Svelte component.
Router API replies are local fixtures. The RFF request body is streamed over loopback.
"""
import argparse
import json
import os
import re
import socket
import subprocess
import time
import urllib.request
from pathlib import Path
from urllib.parse import urlparse, parse_qs
from playwright.sync_api import sync_playwright, expect

PREFIX='/api/modules/admin/files/universal-backup/'
AID='a'*32
MID='b'*64
DIGEST='c'*64
FORMAT={'version':2,'encrypted':False,'compression':'zstd','profile':'balanced'}
FULL={'name':'backup-'+'1'*32+'.rff','created_at':'2026-12-10T00:31:43+03:00','size':211183206,'format':FORMAT}
PROFILE={'id':'profile-1234567890abcdef','name':'NFQWS и AWG','paths':['/opt/etc/nfqws','/opt/etc/awg'],'digest':'d'*64}

class Fixture:
    def __init__(self):
        self.full=[FULL,{**FULL,'name':'backup-'+'2'*32+'.rff','created_at':'2026-12-10T00:26:14+03:00'}, {**FULL,'name':'backup-'+'3'*32+'.rff','created_at':'2026-12-09T19:31:43+03:00','size':230582681,'format':{'version':1,'encrypted':True}}]
        self.archives=[{'name':'backup-'+'4'*32+'.rfub','created_at':'2026-12-08T14:58:41+03:00','size':991}]
        self.job={};self.worker={};self.requests=[];self.unexpected=[];self.profiles=[PROFILE];self.schedules=[];self.counter=0
        self.mount={'id':MID,'label':'USB TEST','kind':'usb','fs':'ext4','point':'/tmp/mnt/test','same_filesystem':False}
        self.full_result={'archive':FULL,'format':FORMAT,'bytes':401709466,'omitted':23,'sha256':DIGEST,'duration_ms':8400}
    def reply(self,route,data,status=200):
        route.fulfill(status=status,content_type='application/json',body=json.dumps(data,ensure_ascii=False))
    def handle(self,route):
        req=route.request;u=urlparse(req.url);p=u.path;method=req.method
        if u.hostname!='127.0.0.1':
            self.unexpected.append('EXTERNAL REQUEST BLOCKED: '+u.scheme+'://'+str(u.hostname));route.abort();return
        if not p.startswith('/api/'):
            route.continue_();return
        if p=='/api/catalog':
            self.reply(route,{'integrations':[{'id':'nfqws','name':'NFQWS','installed':True,'version':'2.0','service_running':True,'detection':{'packages':['nfqws2'],'paths':['/opt/etc/nfqws']}},{'id':'awg','name':'AWG Manager','installed':True,'version':'1.0','service_running':True,'detection':{'packages':['awg-manager'],'paths':['/opt/etc/awg']}}]});return
        if p=='/api/modules/admin/files/list':
            path=parse_qs(u.query).get('path',['/opt'])[0];self.reply(route,{'path':path,'entries':[{'name':'etc','path':path.rstrip('/')+'/etc','kind':'directory','size':0},{'name':'config.txt','path':path.rstrip('/')+'/config.txt','kind':'file','size':128}]});return
        if not p.startswith(PREFIX):
            self.unexpected.append(method+' '+p);self.reply(route,{'error':'FIXTURE_ROUTE_UNKNOWN'},404);return
        op=p[len(PREFIX):];body={}
        if method=='POST' and op!='upload':
            try: body=req.post_data_json or {}
            except Exception: body={}
        self.requests.append((method,op,body))
        if op=='storage-profiles':
            self.reply(route,{'profiles':getattr(self,'storage_profiles',[])})
            return
        if op=='storage-profile':
            expected={'id':'f'*64,'name':'Archive USB','kind':'usb','checked':'2026-12-10T00:31:43+03:00'}
            nas={'id':'1'*64,'name':'Fixture NAS','kind':'smb-native','checked':expected['checked'],'archive_count':3,
                 'connection':{'host':'nas.example.test','port':445,'share':'backups','directory':'','user':'backup','domain':''}}
            if body=={'action':'create','mount_id':MID,'name':expected['name']}:
                self.storage_profiles=[expected]
            elif body=={'action':'check','id':expected['id']}:
                pass
            elif body=={'action':'rename','id':expected['id'],'name':'Renamed USB'}:
                self.storage_profiles=[{**expected,'name':'Renamed USB'}]
            elif body=={'action':'create-native','name':nas['name'],'smb':nas['connection'],'password':'fixture-only'}:
                self.storage_profiles=[nas]
            elif body=={'action':'check','id':nas['id']}:
                pass
            elif body=={'action':'delete','id':expected['id']}:
                self.storage_profiles=[]
            else:
                self.unexpected.append('mounted storage profile request mismatch')
                self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400)
                return
            self.reply(route,{'profiles':self.storage_profiles})
            return
        if op=='external-archives':
            if parse_qs(u.query) not in ({'mount_id': [MID]}, {'storage_profile_id':['1'*64]}):
                self.unexpected.append('mounted archive list contract mismatch')
                self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400)
                return
            self.reply(route,[{'name':FULL['name'],'size':FULL['size'],'created_at':FULL['created_at']}])
            return
        if op in ('full-export','full-import'):
            expected={'confirm':'EXPORT_FULL_BACKUP' if op=='full-export' else 'IMPORT_FULL_BACKUP',
                      'mount_id':MID,'name':FULL['name'],'key':''}
            if op=='full-import':
                expected['size']=FULL['size']
                del expected['key']
            if method!='POST' or body!=expected:
                self.unexpected.append('mounted archive transfer contract mismatch: '+op)
                self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400)
                return
            self.job={'id':'7'*32,'kind':op,'state':'full_verified','phase':'complete',
                      'entries':4228,'bytes':401709466,'external_copied':op=='full-export',
                      'full':self.full_result}
            if op=='full-export':
                self.transfer_polls=0
            self.reply(route,{'id':self.job['id'],'kind':op,'state':'running','phase':'prepare'},202)
            return
        if op=='status' and self.job.get('kind')=='full-export' and self.transfer_polls<2:
            self.transfer_polls+=1
            self.reply(route,{'busy':True,'job':{**self.job,'state':'running','phase':'transfer',
                       'bytes':1048576,'transfer_total':FULL['size'],'external_copied':False},
                       'archives':self.archives,'full_archives':self.full,
                       'profiles':self.profiles,'apply_journals':[],'recovery_stages':[]})
            return
        if op=='status' and self.job.get('kind')=='full-capture' and getattr(self,'capture_polls',0)<2:
            self.capture_polls=getattr(self,'capture_polls',0)+1
            self.reply(route,{'busy':True,'job':{**self.job,'state':'running','phase':'capture','entries':128,'bytes':31457280},'archives':self.archives,'full_archives':self.full,'profiles':self.profiles,'apply_journals':[],'recovery_stages':[]});return
        if op=='status' and self.job.get('kind')=='full-current-prepare-direct' and getattr(self,'direct_polls',0)<2:
            self.direct_polls+=1
            self.reply(route,{'busy':True,'job':{**self.job,'state':'running','phase':'receive' if self.direct_polls==1 else 'prepare','bytes':1048576}})
            return
        if op=='full-current-status':
            self.reply(route,{'state':getattr(self,'current_volume','idle')})
            return
        if op=='status':
            data={'busy':False,'job':self.job,'archives':self.archives,'full_archives':self.full,'profiles':self.profiles,'apply_journals':[],'recovery_stages':[]}
            if getattr(self,'hold_status',False):
                self.held_status=(route,data)
                self.hold_status=False
                return
            self.reply(route,data);return
        if op=='discover':self.reply(route,{'presets':[{'id':'routerforge','name':'RouterForge','paths':['/opt/etc/routerforge']}],'packages':[{'name':'nfqws2','version':'2.0'},{'name':'awg-manager','version':'1.0'}],'package_state':'available'});return
        if op=='mounts':self.reply(route,{'mounts':[self.mount]});return
        if op=='package':
            name=parse_qs(u.query).get('name',[''])[0];path='/opt/etc/nfqws' if name=='nfqws2' else '/opt/etc/awg';self.reply(route,{'paths':[path],'suggested_paths':[path],'omitted':0});return
        if op=='schedules':self.reply(route,{'busy':False,'job':{},'schedules':self.schedules,'profiles':self.profiles});return
        if op=='capture':
            expected={'confirm':'BACKUP_PLAINTEXT_LOCAL','paths':['/opt/etc/nfqws'],'storage_profile_id':'1'*64}
            if method!='POST' or body!=expected:
                self.unexpected.append('selective capture destination mismatch');self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400);return
            self.job={'id':'8'*32,'kind':'capture','state':'verified','external_copied':True,'result':{'archive':self.archives[0],'sha256':'a'*64,'skipped':0,'excluded':0}}
            self.reply(route,{'id':self.job['id'],'kind':'capture','state':'running'},202);return
        if op=='full-preview':
            if body!={'confirm':'PREVIEW_FULL_BACKUP','name':FULL['name'],'key':''}:
                self.unexpected.append('current-volume preview contract');self.reply(route,{},400);return
            self.job={'id':'7'*32,'kind':op,'state':'full_verified','full':self.full_result,
                      'full_preview':{'Sample':[],'Total':0,'ExcludedTmp':True}}
            self.reply(route,{'id':self.job['id'],'kind':op,'state':'running'},202)
            return
        if op=='full-current-prepare-direct':
            expected=getattr(self,'expected_direct',None)
            if method!='POST' or expected is None or body!=expected or getattr(self,'current_volume','idle')!='idle':
                self.unexpected.append('simple current-volume preparation contract');self.reply(route,{},400);return
            self.direct_polls=0
            self.counter+=1
            ident=format(self.counter+4096,'032x')
            if getattr(self,'direct_requires_key',False) and not body.get('key'):
                self.job={'id':ident,'kind':op,'state':'failed','phase':'verify','error':'BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE'}
            else:
                self.current_volume='prepared'
                self.job={'id':ident,'kind':op,'state':'current_prepared','phase':'complete','full':self.full_result}
            self.reply(route,{'id':ident,'kind':op,'state':'running','phase':'prepare'},202)
            return
        if op=='full-current-prepare':
            if body!={'confirm':'PREPARE_CURRENT_RESTORE','name':FULL['name'],'digest':DIGEST,'key':''}:
                self.unexpected.append('current-volume prepare contract');self.reply(route,{},400);return
            self.current_volume='prepared'
            self.job={'id':'6'*32,'kind':op,'state':'current_prepared'}
            self.reply(route,{'id':self.job['id'],'kind':op,'state':'running'},202)
            return
        if op=='full-current-activate':
            if body!={'confirm':'ACTIVATE_CURRENT_RESTORE'}:
                self.unexpected.append('current-volume activation contract');self.reply(route,{},400);return
            self.current_volume='restored'
            self.job={}
            self.reply(route,{'state':'activation_pending'},202)
            return
        if op=='full-current-forget':
            if body!={'confirm':'FORGET_CURRENT_RESTORE_SAFETY_COPY'}:
                self.unexpected.append('current-volume safety copy contract');self.reply(route,{},400);return
            self.current_volume='idle'
            self.reply(route,{'state':'idle'})
            return
        if op=='full-current-discard':
            if body!={'confirm':'DISCARD_CURRENT_RESTORE'}:
                self.unexpected.append('discard preparation contract');self.reply(route,{},400);return
            self.current_volume='idle'
            self.job={}
            self.reply(route,{'state':'idle'})
            return
        if op=='full-capture':
            if body.get('confirm')!='CAPTURE_LIVE_ENTWARE' or body.get('encrypt') is not False or body.get('profile')!='maximum' or body.get('key')!='' or body.get('mount_id')!=MID or body.get('remote_only') is not False:
                self.unexpected.append('full-capture payload mismatch');self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400);return
            self.job={'id':'9'*32,'kind':'full-capture','state':'full_verified','phase':'complete','external_copied':True,'entries':4228,'bytes':401709466,'full':{**self.full_result,'format':{**FORMAT,'profile':'maximum'}}}
            self.reply(route,{'id':self.job['id'],'kind':'full-capture','state':'running','phase':'capture'},202);return
        if op=='download':
            route.fulfill(status=200,headers={'content-type':'application/octet-stream','content-disposition':'attachment; filename="fixture-backup.rff"'},body=b'LOCAL MOCK ONLY');return
        if op=='schedule':
            if body.get('operation')=='edit':
                expected={'operation':'edit','confirm':'EDIT_BACKUP_SCHEDULE','profile_id':PROFILE['id'],
                          'calendar':{'mode':'weekly','time':'04:15','zone':'Europe/Moscow','weekday':1}}
                if method!='POST' or body!=expected or len(self.schedules)!=1:
                    self.unexpected.append('calendar schedule edit contract mismatch')
                    self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400)
                    return
                self.schedules[0].update(calendar=expected['calendar'],hours=0)
                self.reply(route,{'schedules':self.schedules})
                return
            if body.get('full'):
                expected={'operation':'create','confirm':'STORE_KEY_AND_SCHEDULE_BACKUP','profile_id':'',
                          'name':'Local Full','full':{'compression':'fast','encrypted':False},
                          'hours':24,'keep':7,'key':'','enable_now':False}
                if method!='POST' or body!=expected:
                    self.unexpected.append('local full schedule create contract mismatch')
                    self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400)
                    return
                self.schedules.append({'profile':{'id':'full-rule','name':'Local Full','paths':[]},
                                       'full':expected['full'],'hours':24,'keep':7,'enabled':False,
                                       'state':'disabled','archives':[]})
                self.reply(route,{'schedules':self.schedules})
                return
            expected={'operation':'create','confirm':'STORE_KEY_AND_SCHEDULE_BACKUP',
                      'profile_id':PROFILE['id'],'profile_digest':PROFILE['digest'],
                      'key':'e'*64,'hours':6,'keep':2,'mount_id':MID,'enable_now':False}
            if method!='POST' or body!=expected:
                self.unexpected.append('schedule request contract mismatch')
                self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400)
                return
            self.schedules.append({'profile':PROFILE,'state':'disabled','enabled':False,
                                   'hours':6,'keep':2,'mount_id':MID,'archives':[]})
            self.reply(route,{'schedules':self.schedules})
            return
        if op=='upload':
            route.continue_()
            return
        if op=='rff-job':
            if self.worker['kind']=='rff-stage' and getattr(self,'stage_polls',0)<4:
                self.stage_polls=getattr(self,'stage_polls',0)+1
                self.reply(route,{'busy':True,'job':{**self.worker,'entries':128,'bytes':31457280}})
                return
            self.reply(route,{'busy':False,'job':self.worker});return
        if op.startswith('rff-') and method=='POST':
            action=op[4:];self.counter+=1
            if body.get('archive')!=AID:
                self.unexpected.append('worker archive mismatch: '+action);self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400);return
            if action not in ('verify','targets'):
                if body.get('mount')!=MID or body.get('digest')!=DIGEST or not re.fullmatch('[a-f0-9]{64}',body.get('key','')):
                    self.unexpected.append('worker identity/key mismatch: '+action);self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400);return
            if action in ('stage','promote','rollback','resume') and body.get('confirm') is not True:
                self.unexpected.append('worker confirmation missing: '+action);self.reply(route,{'error':'FIXTURE_PAYLOAD_INVALID'},400);return
            ident=f'{self.counter:032x}'
            self.worker={'id':ident,'kind':op,'state':'verified','entries':4228,'bytes':401709466}
            if action=='verify': self.worker.update(worker={'Archive':{'sha256':DIGEST,'format':FORMAT},'State':'archive_verified'},full_preview={'Total':4228,'Sample':[{'Path':'opt/etc/nfqws','Kind':'directory'},{'Path':'opt/tmp','Kind':'excluded'}]})
            elif action=='targets':self.worker['worker_targets']=[self.mount]
            else:
                state={'preflight':'target_verified','stage':'staged','promote':'restored','rollback':'rolled_back','status':'promotion_pending','resume':'restored'}.get(action)
                if not state:self.unexpected.append('unknown worker action '+action);self.reply(route,{'error':'FIXTURE_ROUTE_UNKNOWN'},404);return
                self.worker['worker']={'State':state,'Destination':'rff-restored-'+AID if state=='restored' else ''}
            self.reply(route,{'id':ident,'kind':op,'state':'running'},202);return
        self.unexpected.append(method+' '+op);self.reply(route,{'error':'FIXTURE_ROUTE_UNKNOWN'},404)

HTML='''<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>RouterForge / Backup Center candidate</title></head><body><main class="page" id="app"></main><script type="module" src="/__rf_ux_preview.js"></script></body></html>'''
JS='''import '@fontsource/inter/400.css';
import '@fontsource/inter/500.css';
import '@fontsource/inter/600.css';
import '@fontsource/inter/700.css';
import '@fontsource/roboto-mono/400.css';
import '../../../components/core/frontend/src/app.css';
import '../../../components/core/frontend/src/admin-shell.css';
import '../../../components/core/frontend/src/routerforge-shell.css';
import './module.css';
import { mount } from 'svelte';
import UniversalBackup from './UniversalBackup.svelte';
const theme=document.createElement('style');theme.textContent=`:root{--accent:#39df21;--rf-accent:#39df21;--rf-accent-soft:rgba(57,223,33,.08);--rf-accent-border:rgba(57,223,33,.32);--rf-accent-hover:rgba(57,223,33,.16);--bg:#121416;--rf-bg:#121416;--rf-surface:#17191c;--rf-surface-2:#1d2123;--rf-hover:#24282b;--rf-border:#303539;--rf-text:#f2f4f4;--rf-muted:#a0a9b0}.page{width:min(1200px,calc(100% - 32px));margin:0 auto;padding:16px 0}@media(max-width:520px){.page{width:calc(100% - 16px);padding:8px 0}}`;document.head.append(theme);
const locale=new URLSearchParams(location.search).get('locale')==='en'?'en':'ru';document.documentElement.lang=locale;
mount(UniversalBackup,{target:document.getElementById('app'),props:{locale,active:true}});
'''

VITE_UPLOAD = r'''
import config from './vite.config.js';
export default {
  ...config,
  plugins: [...config.plugins, {
    name: 'acceptance-upload',
    configureServer(server) {
      server.middlewares.use('/api/modules/admin/files/universal-backup/upload', (req, res) => {
        if (req.method !== 'POST' ||
            req.headers['content-type'] !== 'application/octet-stream' ||
            req.headers['x-routerforge-backup-upload'] !== 'IMPORT_BACKUP_UPLOAD' ||
            !['recovery-rff','auto'].includes(req.headers['x-routerforge-backup-format'])) {
          res.writeHead(400).end(JSON.stringify({error:'FIXTURE_PAYLOAD_INVALID'}));
          return;
        }
        let bytes = 0;
        req.on('data', chunk => { bytes += chunk.length; });
        req.on('end', () => {
          setTimeout(() => {
            const complete = bytes === 262144;
            res.writeHead(complete ? 200 : 400, {'content-type':'application/json'});
            const format={version:2,encrypted:false,compression:'zstd',profile:'balanced'};
            const full={archive:{name:'backup-'+'1'.repeat(32)+'.rff',size:211183206,created_at:'2026-12-10T00:31:43+03:00'},format,sha256:'c'.repeat(64),bytes:401709466};
            res.end(JSON.stringify(complete ? (req.headers['x-routerforge-backup-format']==='auto' ? {
              id:'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',kind:'full-import',state:'full_verified',full
            } : {id:'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',worker_format:format}) : {error:'FIXTURE_PAYLOAD_INVALID'}));
          }, 600);
        });
      });
    }
  }]
};
'''


def acceptance(repo, evidence, node, chrome):
    frontend=repo/'modules/admin/frontend'; out=evidence/'screenshots';out.mkdir(parents=True,exist_ok=True)
    files={frontend/'__rf_ux_preview.html':HTML,frontend/'__rf_ux_preview.js':JS,frontend/'__rf_upload_vite.config.mjs':VITE_UPLOAD}
    for p in files:
        if p.exists(): raise RuntimeError('FIXTURE_FILE_EXISTS '+str(p))
    with socket.socket() as sock:
        sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
    url=f'http://127.0.0.1:{port}/__rf_ux_preview.html'
    fixture=Fixture();errors=[];passed=[];server=None;created=[]
    def check(label,condition=True):
        if not condition:raise AssertionError(label)
        passed.append(label);print('PASS / CHROMIUM / '+label,flush=True)
    def snap(page,name):
        page.screenshot(path=str(out/(name+'.png')),full_page=True,animations='disabled')
    def button(page,label,exact=True):return page.get_by_role('button',name=label,exact=exact)
    def tab(page,label):page.locator('.ubr-tabs').get_by_role('button',name=label,exact=True).click()
    def open_page(page,lang='ru'):
        page.goto(url+'?locale='+lang,wait_until='domcontentloaded',timeout=60000)
        expect(page.get_by_role('button',name=re.compile('^Создать копию' if lang=='ru' else '^Create backup')).first).to_be_enabled(timeout=30000)
    def no_overflow(page):return page.evaluate('document.documentElement.scrollWidth <= document.documentElement.clientWidth + 2')
    try:
        for p,c in files.items():
            with p.open('x',encoding='utf-8') as stream:
                created.append(p)
                stream.write(c)
        with (evidence/'vite-preview.log').open('wb') as log:
            server=subprocess.Popen([str(node),str(frontend/'node_modules/vite/bin/vite.js'),'--host','127.0.0.1','--port',str(port),'--strictPort','--config',str(frontend/'__rf_upload_vite.config.mjs')],cwd=frontend,stdout=log,stderr=subprocess.STDOUT)
            for i in range(120):
                if server.poll() is not None:raise RuntimeError('VITE_PREVIEW_EXITED')
                try:
                    with urllib.request.urlopen(url,timeout=1) as r:
                        if r.status==200:break
                except Exception:time.sleep(.5)
            else:raise RuntimeError('VITE_PREVIEW_TIMEOUT')
            with sync_playwright() as pw:
                browser=pw.chromium.launch(executable_path=str(chrome) if chrome else None,headless=True,args=['--disable-background-networking','--no-default-browser-check','--no-first-run'])
                context=browser.new_context(viewport={'width':1440,'height':1000},locale='ru-RU',timezone_id='Europe/Moscow',accept_downloads=True)
                context.route('**/*',fixture.handle)
                page=context.new_page();page.set_default_timeout(20000);page.on('pageerror',lambda error:errors.append(str(error)));page.on('dialog',lambda d:d.accept())
                open_page(page);expect(page.get_by_test_id('backup-row')).to_have_count(3);check('RU overview / recent three');snap(page,'01-overview-ru')
                button(page,'Все копии').click();expect(page.get_by_test_id('backup-row')).to_have_count(4);check('compact combined archive list');snap(page,'02-archives-ru')
                button(page,'Полные').click();expect(page.get_by_test_id('backup-row')).to_have_count(3);button(page,'Выборочные').click();expect(page.get_by_test_id('backup-row')).to_have_count(1);button(page,'Все').click();check('archive type filters')
                page.get_by_role('textbox',name='Поиск копий').fill('111111');expect(page.get_by_test_id('backup-row')).to_have_count(1);page.get_by_role('textbox',name='Поиск копий').fill('');check('archive search')
                page.get_by_test_id('backup-row').first.get_by_role('button',name='Другие действия').click();expect(button(page,'Проверить копию')).to_be_visible();check('archive advanced actions')
                page.get_by_test_id('backup-row').first.get_by_role('button',name='Восстановить файлы',exact=True).click();expect(page.locator('.ubr-restore-wizard')).to_be_visible();check('existing full-file recovery route')
                button(page,'Проверить и открыть содержимое').click()
                button(page,'Подготовить для текущего тома').click()
                expect(page.get_by_text('Дерево и пакеты управления проверены. Для переключения подтвердите восстановление.',exact=True)).to_be_visible(timeout=30000)
                snap(page,'02b-current-volume-prepared-ru')
                button(page,'Удалить подготовку').click()
                expect(button(page,'Удалить подготовку')).to_have_count(0)
                check('current-volume prepare and discard API contracts')
                fixture.current_volume='prepared'
                button(page,'Обновить',True).click()
                button(page,'Восстановить полную копию').click()
                expect(page.get_by_text('Система восстановлена',exact=True)).to_be_visible(timeout=30000)
                snap(page,'02c-current-volume-restored-ru')
                page.reload()
                tab(page,'Настройки')
                button(page,'История операций',False).click()
                expect(page.get_by_text('Система восстановлена',exact=True)).to_be_visible(timeout=30000)
                button(page,'Удалить страховочную копию').click()
                expect(button(page,'Удалить страховочную копию')).to_have_count(0)
                check('current-volume activation, persisted outcome and safety-copy cleanup')
                fixture.current_volume='restored_unverified'
                page.reload()
                tab(page,'Настройки')
                button(page,'История операций',False).click()
                result=page.get_by_role('region',name='Данные восстановлены, службы требуют проверки')
                expect(result).to_be_visible(timeout=30000)
                expect(result.get_by_text(re.compile('Работоспособность всех служб не подтверждена.*Страховочная копия сохранена'))).to_be_visible()
                expect(page.get_by_text('Система восстановлена',exact=True)).to_have_count(0)
                expect(button(page,'Удалить страховочную копию')).to_be_visible()
                check('current-volume unverified third-party health warning')
                fixture.current_volume='activation_failed'
                page.reload()
                tab(page,'Настройки')
                button(page,'История операций',False).click()
                expect(page.get_by_text('Восстановление не запущено',exact=True)).to_be_visible(timeout=30000)
                expect(button(page,'Удалить подготовку')).to_be_visible()
                check('current-volume terminal activation failure')
                fixture.current_volume='idle'
                fixture.job={}
                page.reload();expect(page.get_by_role('button',name=re.compile('^Создать копию')).first).to_be_enabled(timeout=30000)
                button(page,'Восстановить',False).first.click()
                simple=page.get_by_test_id('simple-restore');expect(simple).to_be_visible()
                expect(simple.get_by_label('Где находится копия?')).to_have_value('local')
                simple.get_by_label('Какую копию восстановить?').select_option(FULL['name'])
                expect(simple.get_by_label('Ключ восстановления')).to_have_count(0)
                fixture.expected_direct={'confirm':'PREPARE_SELECTED_FULL_RESTORE','name':FULL['name'],'key':''}
                start=len(fixture.requests)
                simple.get_by_role('button',name='Продолжить',exact=True).click()
                expect(simple.get_by_text('Всё готово к восстановлению',exact=True)).to_be_visible(timeout=30000)
                expect(simple.get_by_role('button',name='Восстановить систему',exact=True)).to_be_enabled()
                mutations=[a for m,a,_ in fixture.requests[start:] if m=='POST']
                check('simple local / one server preparation / no preview or activation',mutations==['full-current-prepare-direct'])
                snap(page,'02d-simple-local-ready-ru')
                # The default dialog handler accepts. Check reload before final activation;
                # no browser-side automation may send the destructive request on reconnect.
                page.reload()
                simple=page.get_by_test_id('simple-restore')
                expect(simple.get_by_text('Всё готово к восстановлению',exact=True)).to_be_visible(timeout=30000)
                check('simple prepared state survives reload / no auto-activation',not any(m=='POST' and a=='full-current-activate' for m,a,_ in fixture.requests[start:]))
                simple.get_by_role('button',name='Восстановить систему',exact=True).click()
                expect(simple.get_by_text('Система восстановлена',exact=True)).to_be_visible(timeout=30000)
                check('simple restore requires explicit final activation',[a for m,a,_ in fixture.requests[start:] if m=='POST']==['full-current-prepare-direct','full-current-activate'])
                simple.get_by_text('Страховочная копия',exact=True).click();simple.get_by_role('button',name='Удалить страховочную копию').click()
                expect(simple.get_by_role('button',name='Продолжить',exact=True)).to_be_visible(timeout=30000)
                # Direct from configured NAS; no separate import, preview or manual extraction.
                fixture.storage_profiles=[{'id':'1'*64,'name':'Fixture NAS','kind':'smb-native','checked':'2026-12-10T00:31:43+03:00'}]
                tab(page,'Обзор');button(page,'Обновить',True).click();button(page,'Восстановить',False).first.click()
                simple=page.get_by_test_id('simple-restore')
                simple.get_by_label('Где находится копия?').select_option('nas:'+'1'*64)
                simple.get_by_label('Какую копию восстановить?').select_option(FULL['name'])
                fixture.expected_direct={'confirm':'PREPARE_SELECTED_FULL_RESTORE','name':FULL['name'],'key':'','storage_profile_id':'1'*64,'size':FULL['size']}
                start=len(fixture.requests)
                snap(page,'02e-simple-nas-ru')
                simple.get_by_role('button',name='Продолжить',exact=True).click()
                expect(simple.get_by_text('Всё готово к восстановлению',exact=True)).to_be_visible(timeout=30000)
                check('simple NAS / one direct preparation',[a for m,a,_ in fixture.requests[start:] if m=='POST']==['full-current-prepare-direct'])
                simple.get_by_role('button',name='Отменить подготовку').click()
                expect(simple.get_by_role('button',name='Продолжить',exact=True)).to_be_visible(timeout=30000)
                # USB source and optional key: request key only when archive rejects empty key.
                simple.get_by_label('Где находится копия?').select_option(MID)
                simple.get_by_label('Какую копию восстановить?').select_option(FULL['name'])
                fixture.expected_direct={'confirm':'PREPARE_SELECTED_FULL_RESTORE','name':FULL['name'],'key':'','mount_id':MID,'size':FULL['size']}
                fixture.direct_requires_key=True
                simple.get_by_role('button',name='Продолжить',exact=True).click()
                expect(simple.get_by_label('Ключ восстановления')).to_be_visible(timeout=30000)
                expect(simple.get_by_role('button',name='Продолжить',exact=True)).to_be_disabled()
                simple.get_by_label('Ключ восстановления').fill('e'*64)
                fixture.expected_direct['key']='e'*64
                simple.get_by_role('button',name='Продолжить',exact=True).click()
                expect(simple.get_by_text('Всё готово к восстановлению',exact=True)).to_be_visible(timeout=30000)
                check('simple USB / prompts for key on encrypted backup')
                fixture.direct_requires_key=False
                simple.get_by_role('button',name='Отменить подготовку').click()
                expect(simple.get_by_role('button',name='Продолжить',exact=True)).to_be_visible(timeout=30000)
                # PC source uses the real loopback upload path followed by direct preparation.
                simple.get_by_label('Где находится копия?').select_option('computer')
                payload=b'RFRFF\n'+bytes([2,1,6,0])+bytes(262144-10)
                simple.locator('input[type=file]').set_input_files({'name':'test.rff','mimeType':'application/octet-stream','buffer':payload})
                fixture.expected_direct={'confirm':'PREPARE_SELECTED_FULL_RESTORE','name':FULL['name'],'key':''}
                start=len(fixture.requests)
                simple.get_by_role('button',name='Продолжить',exact=True).click()
                expect(simple.get_by_text('Всё готово к восстановлению',exact=True)).to_be_visible(timeout=30000)
                mutations=[a for m,a,_ in fixture.requests[start:] if m=='POST']
                check('simple PC / streamed upload followed by one direct preparation',mutations==['upload','full-current-prepare-direct'])
                simple.get_by_role('button',name='Отменить подготовку').click()
                expect(simple.get_by_role('button',name='Продолжить',exact=True)).to_be_visible(timeout=30000)
                fixture.storage_profiles=[]
                fixture.expected_direct=None
                fixture.job={}

                tab(page,'Обзор');button(page,'Создать копию',False).first.click();expect(page.get_by_test_id('backup-wizard')).to_be_visible();snap(page,'03-create-choice-ru')
                button(page,re.compile('^Все приложения и данные'),False).click();expect(page.get_by_text('Что войдёт в копию?',exact=True)).to_be_visible();snap(page,'04-create-contents-ru');button(page,'Продолжить').click()
                expect(page.get_by_text('Как защитить копию?',exact=True)).to_be_visible();check('full backup wizard protection');snap(page,'05-create-protection-ru')
                button(page,'Создать ключ').click();expect(button(page,'Скачать ключ')).to_be_enabled()
                with page.expect_download() as download:button(page,'Скачать ключ').click()
                check('recovery key download');download.value.cancel()
                page.get_by_role('checkbox').first.uncheck();page.get_by_text('Дополнительные настройки · сжатие',exact=True).click();page.locator('.ubr-flow select').select_option('maximum');button(page,'Продолжить').click();expect(button(page,'Создать полную копию')).to_be_disabled();snap(page,'06-create-review-ru')
                page.get_by_label('Хранилище').select_option(MID);page.get_by_role('checkbox').first.check();button(page,'Создать полную копию').click();expect(page.get_by_role('progressbar').first).to_be_visible();snap(page,'06b-capture-active-ru');expect(page.locator('.ubr-result-card')).to_have_count(0);expect(page.locator('.ubr-result-card')).to_be_visible(timeout=30000);expect(page.get_by_role('progressbar')).to_have_count(0);check('capture result replaces active job');check('full capture / real request contract / confirmation');snap(page,'07-create-result-ru')
                tab(page,'Обзор');button(page,'Создать копию',False).first.click();button(page,re.compile('^Отдельные приложения'),False).click();expect(page.get_by_text('NFQWS',exact=True)).to_be_visible();expect(page.get_by_text('AWG Manager',exact=True)).to_be_visible();snap(page,'08-app-selection-ru');check('detected third-party applications')
                page.locator('.source-row').filter(has_text='NFQWS').first.get_by_role('button',name=re.compile('Добавить')).click();expect(button(page,'Продолжить')).to_be_enabled();check('selection enables continuation')
                expect(page.locator('.notice')).to_be_visible()
                button(page,'Закрыть').click()
                expect(page.locator('.notice')).to_have_count(0)
                check('workflow feedback cleared on exit')
                fixture.storage_profiles=[{'id':'1'*64,'name':'Fixture NAS','kind':'smb-native','checked':'2026-12-10T00:31:43+03:00'}]
                open_page(page)
                tab(page,'Обзор');button(page,'Создать копию',False).first.click();button(page,re.compile('^Отдельные приложения'),False).click()
                page.locator('.source-row').filter(has_text='NFQWS').first.get_by_role('button',name=re.compile('Добавить')).click()
                button(page,'Продолжить').click()
                page.get_by_label(re.compile('Шифровать копию')).uncheck()
                button(page,'Продолжить').click()
                page.get_by_label('Хранилище').select_option('nas:'+'1'*64)
                snap(page,'08b-selective-external-review-ru')
                page.locator('.ubr-flow-footer').get_by_role('button',name='Создать копию',exact=True).click()
                expect(page.get_by_text('Копия сохранена и проверена на внешнем хранилище.',exact=True)).to_be_visible(timeout=30000)
                snap(page,'08c-selective-external-result-ru')
                check('selective capture publishes to chosen storage in one request')

                tab(page,'Обзор');button(page,'Восстановить',False).first.click();expect(page.get_by_test_id('simple-restore')).to_be_visible();snap(page,'09-recovery-choice-ru')
                page.get_by_text('Другие варианты восстановления',exact=True).click();button(page,'Подготовить отдельный накопитель').click()
                flow=page.get_by_test_id('recovery-flow')
                expect(flow).to_be_visible()
                snap(page,'10-recovery-upload-ru')
                cdp=context.new_cdp_session(page)
                cdp.send('Network.enable')
                cdp.send('Network.emulateNetworkConditions', {
                    'offline':False,'latency':50,'downloadThroughput':1048576,
                    'uploadThroughput':65536
                })
                payload={'name':'fixture.rff','mimeType':'application/octet-stream','buffer':bytes(262144)}
                flow.locator('input[type=file]').set_input_files(payload)
                button(page,'Загрузить копию').click()
                progress=flow.locator('progress[value]')
                page.wait_for_function('''() => {
                    const progress = document.querySelector('[data-testid=recovery-flow] progress[value]');
                    return progress && progress.value > 0 && progress.value < progress.max;
                }''',timeout=12000)
                expect(progress).to_have_attribute('max','262144')
                snap(page,'10b-upload-active-ru')
                check('real RFF HTTP upload reports partial bytes')
                button(page,'Остановить операцию').click()
                expect(flow.get_by_text('Операция отменена.',exact=True)).to_be_visible()
                expect(flow.get_by_role('progressbar')).to_have_count(0)
                expect(button(page,'Проверить копию')).to_have_count(0)
                check('RFF upload cancellation leaves archive unverified')
                flow.locator('input[type=file]').set_input_files({**payload,'name':'retry.rff'})
                expect(flow.get_by_text('Операция отменена.',exact=True)).to_have_count(0)
                button(page,'Загрузить копию').click()
                expect(flow.get_by_text('Сервер завершает приём файла',exact=True)).to_be_visible(timeout=15000)
                expect(button(page,'Проверить копию')).to_be_enabled(timeout=15000)
                expect(flow.get_by_role('progressbar')).to_have_count(0)
                cdp.detach()
                check('RFF upload completion unlocks verification')
                button(page,'Проверить копию').click()
                expect(flow.get_by_text('Резервная копия проверена',exact=True)).to_be_visible()
                check('recovery upload / verify')
                button(page,'Создать ключ').click();expect(button(page,'Скачать ключ')).to_be_enabled();flow.locator('select').select_option(MID);button(page,'Проверить накопитель').click();expect(flow.get_by_text('Копия и накопитель готовы',exact=True)).to_be_visible();snap(page,'11-recovery-prepare-ru');button(page,'Подготовить данные').click();expect(flow.get_by_role('progressbar')).to_be_visible();snap(page,'11b-stage-active-ru');expect(flow.get_by_text('Данные подготовлены и проверены',exact=True)).to_be_visible();button(page,'Завершить подготовку').click();expect(flow.get_by_text('Данные готовы к проверке',exact=True)).to_be_visible();expect(flow.get_by_text('Автоматический запуск восстановленной системы пока не поддерживается.',exact=True)).to_be_visible();check('RFF prepare / promote / honest activation boundary');snap(page,'12-recovery-result-ru');button(page,'Отменить подготовку').click();expect(flow.get_by_text('Подготовка отменена',exact=True)).to_be_visible();check('RFF rollback')
                tab(page,'Обзор');expect(button(page,re.compile('^Новая флешка'),False)).to_have_count(0);check('no separate drive replacement wizard')
                tab(page,'Копии')
                row=page.get_by_test_id('backup-row').first
                row.get_by_role('button',name='Другие действия').click()
                row.get_by_role('button',name='Копировать в другое хранилище').click()
                page.locator('select').filter(has=page.locator('option[value='+MID+']')).select_option(MID)
                button(page,'Скопировать').click()
                expect(page.get_by_role('progressbar').first).to_have_attribute('max',str(FULL['size']))
                snap(page,'13a-mounted-rff-transfer-ru')
                expect(page.get_by_text('Копия сохранена и проверена на внешнем хранилище.',exact=True)).to_be_visible(timeout=30000)
                snap(page,'13b-mounted-rff-complete-ru')
                check('mounted RFF export request, measured transfer and verified outcome')
                tab(page,'Копии')
                button(page,'Загрузить копию').click()
                page.get_by_label('Источник').select_option('external')
                page.locator('select').filter(has=page.locator('option[value='+MID+']')).select_option(MID)
                button(page,'Показать копии').click()
                page.get_by_label('Копия в хранилище').select_option(FULL['name'])
                page.get_by_label('Архив зашифрован').uncheck()
                snap(page,'13c-mounted-rff-import-ru')
                button(page,'Загрузить и проверить').click()
                expect(page.locator('.ubr-result-card')).to_be_visible(timeout=30000)
                check('mounted RFF list and exact-length import request')
                tab(page,'Автоматизация');expect(button(page,'Новое расписание')).to_be_enabled(timeout=30000);snap(page,'14-automation-ru');button(page,'Новое расписание').click();expect(page.get_by_text('1. Что сохранить',exact=True)).to_be_visible();snap(page,'15-schedule-form-ru');check('automation create form')
                panel=page.locator('.schedule-form')
                panel.get_by_label('Набор приложений и файлов').select_option(PROFILE['id'])
                panel.get_by_label('Частота создания').select_option('6')
                panel.get_by_label('Хранить последних копий').select_option('2')
                panel.get_by_label('Хранилище').select_option(MID)
                panel.get_by_text('Ввести или посмотреть ключ',exact=True).click()
                panel.get_by_label('Ключ восстановления').fill('e'*64)
                panel.get_by_label(re.compile('Ключ сохранён отдельно')).check()
                panel.get_by_label('Включить расписание сразу').uncheck()
                button(page,'Сохранить выключенным').click()
                expect(panel).to_have_count(0)
                expect(page.locator('.schedule-list').get_by_text(PROFILE['name'],exact=True)).to_be_visible()
                expect(page.locator('.schedule-list').get_by_text(re.compile('Выключено'))).to_be_visible()
                check('create disabled schedule validates complete API request and renders outcome')
                snap(page,'15b-schedule-created-ru')
                button(page,'Изменить время').click()
                panel.get_by_label('Тип расписания').select_option('weekly')
                panel.get_by_label('Время',exact=True).fill('04:15')
                panel.get_by_label('Часовой пояс').fill('Europe/Moscow')
                snap(page,'15c-schedule-calendar-edit-ru')
                button(page,'Сохранить время').click()
                expect(panel).to_have_count(0)
                expect(page.locator('.schedule-list').get_by_text(re.compile('04:15.*Europe/Moscow'))).to_be_visible()
                expect(page.locator('.schedule-list').get_by_text(re.compile('Выключено'))).to_be_visible()
                check('weekly timing edit preserves the disabled schedule')
                button(page,'Новое расписание').click()
                panel.get_by_label('Тип копии').select_option(label='Полная копия Entware')
                panel.get_by_label('Название расписания').fill('Local Full')
                panel.get_by_label('Сжатие').select_option('fast')
                panel.get_by_label('Хранить последних копий').select_option('7')
                panel.get_by_label('Шифровать копию').uncheck()
                panel.get_by_label(re.compile('Разрешаю хранить незашифрованные')).check()
                panel.get_by_label('Включить расписание сразу').uncheck()
                snap(page,'15d-schedule-full-ru')
                button(page,'Сохранить выключенным').click()
                expect(panel).to_have_count(0)
                expect(page.locator('.schedule-list').get_by_text('Local Full',exact=True)).to_be_visible()
                check('local full RFF schedule contract and plaintext consent')
                tab(page,'Настройки');expect(page.get_by_text('Хранилища и настройки',exact=True)).to_be_visible();snap(page,'16-settings-ru');check('settings')
                button(page,'Добавить хранилище').click()
                page.get_by_test_id('backup-storage-kind').select_option(label='Подключённый том')
                page.get_by_test_id('backup-mounted-volume').select_option(MID)
                page.get_by_label('Имя хранилища').fill('Archive USB')
                button(page,'Сохранить профиль').click()
                expect(page.locator('.storage-card').get_by_text('Archive USB',exact=True)).to_be_visible()
                button(page,'Проверить').click()
                expect(page.get_by_text('Хранилище доступно',exact=True)).to_be_visible()
                snap(page,'16b-storage-profile-ru')
                button(page,'Переименовать').click()
                page.get_by_label('Имя хранилища').fill('Renamed USB')
                button(page,'Сохранить имя').click()
                expect(page.locator('.storage-card').get_by_text('Renamed USB',exact=True)).to_be_visible()
                button(page,'Удалить').click()
                expect(page.locator('.storage-card').get_by_text('Renamed USB',exact=True)).to_have_count(0)
                check('mounted storage profile lifecycle')
                button(page,'Добавить хранилище').click()
                page.get_by_test_id('backup-storage-kind').select_option(label='SMB 2/3')
                for label, example, value in [
                    ('Сервер','192.168.1.50 или nas.local',''), ('Порт','445','445'),
                    ('Общая папка','Backups',''), ('Вложенный каталог (необязательно)','RouterForge/Backups',''),
                    ('Пользователь','backup-user',''), ('Домен (необязательно)','WORKGROUP',''),
                    ('Пароль','Введите пароль',''), ('Имя хранилища','Домашнее хранилище',''),
                ]:
                    field=page.get_by_label(label,exact=True)
                    expect(field).to_have_attribute('placeholder',example)
                    expect(field).to_have_value(value)
                    expect(page.locator('#'+field.get_attribute('aria-describedby'))).to_be_visible()
                expect(button(page,'Сохранить профиль')).to_be_disabled()
                snap(page,'16c-smb-hints-empty-ru')
                check('Russian storage examples and descriptions are not input values')
                # Keep the actual periodic status response pending while typing.
                field=page.get_by_label('Сервер',exact=True)
                field.fill('nas.example')
                field.focus()
                fixture.held_status=None
                fixture.hold_status=True
                with page.expect_request(lambda request: request.url.endswith(PREFIX+'status'),timeout=20000):
                    pass
                page.wait_for_timeout(200)
                if fixture.held_status is None: raise AssertionError('status poll was not held')
                try:
                    expect(field).to_be_enabled(timeout=1000)
                    expect(field).to_be_focused(timeout=1000)
                    field.press('End')
                    field.press_sequentially('.test')
                    expect(field).to_have_value('nas.example.test')
                finally:
                    held,data=fixture.held_status
                    fixture.reply(held,data)
                    fixture.held_status=None
                expect(field).to_be_focused(timeout=1000)
                expect(field).to_have_value('nas.example.test')
                check('background status polling preserves focused NAS input and draft')
                page.get_by_label('Общая папка',exact=True).fill('backups')
                page.get_by_label('Пользователь',exact=True).fill('backup')
                page.get_by_label('Имя хранилища',exact=True).fill('Fixture NAS')
                snap(page,'16c-smb-profile-form-ru')
                page.get_by_label('Пароль',exact=True).fill('fixture-only')
                button(page,'Сохранить профиль').click()
                expect(page.locator('.storage-card').get_by_text('Fixture NAS',exact=True)).to_be_visible()
                expect(page.get_by_label('Пароль',exact=True)).to_have_count(0)
                button(page,'Добавить хранилище').click()
                page.get_by_test_id('backup-storage-kind').select_option(label='SMB 2/3')
                expect(page.get_by_label('Пароль',exact=True)).to_have_value('')
                button(page,'Закрыть').click()
                button(page,'Проверить').click()
                expect(page.get_by_text('Хранилище доступно',exact=True)).to_be_visible()
                check('native SMB profile payload, password clearing and check')

                page.set_viewport_size({'width':390,'height':844});open_page(page);check('mobile overview no overflow',no_overflow(page));snap(page,'17-overview-mobile-ru');button(page,'Все копии').click();check('mobile archives no overflow',no_overflow(page));snap(page,'18-archives-mobile-ru');tab(page,'Обзор');button(page,'Создать копию',False).first.click();button(page,re.compile('^Все приложения и данные'),False).click();check('mobile wizard no overflow',no_overflow(page));snap(page,'19-create-mobile-ru')
                page.set_viewport_size({'width':1440,'height':1000});open_page(page,'en');expect(page.get_by_text('Recent backups',exact=True)).to_be_visible();snap(page,'20-overview-en');check('English overview');button(page,'All backups').click();expect(page.get_by_text('Your backups',exact=True)).to_be_visible();snap(page,'21-archives-en');check('English archives')
                tab(page,'Overview');button(page,'Create backup',False).first.click();expect(page.get_by_test_id('backup-wizard')).to_be_visible();snap(page,'22-create-en');check('English create wizard')
                open_page(page,'en');button(page,'Recover',False).first.click();expect(page.get_by_test_id('simple-restore').get_by_label('Where is your backup?')).to_be_visible();snap(page,'23-recovery-en');check('English recovery wizard')
                tab(page,'Automation');button(page,'New schedule').click();snap(page,'24-automation-en');check('English automation wizard')
                tab(page,'Settings')
                button(page,'Add storage').click()
                page.get_by_test_id('backup-storage-kind').select_option(label='SMB 2/3')
                expect(page.get_by_label('Password', exact=True)).to_be_visible()
                for label, example, value in [
                    ('Server','192.168.1.50 or nas.local',''), ('Port','445','445'),
                    ('Share','Backups',''), ('Subdirectory (optional)','RouterForge/Backups',''),
                    ('User','backup-user',''), ('Domain (optional)','WORKGROUP',''),
                    ('Password','Enter password',''), ('Storage name','Home storage',''),
                ]:
                    field=page.get_by_label(label,exact=True)
                    expect(field).to_have_attribute('placeholder',example)
                    expect(field).to_have_value(value)
                    expect(page.locator('#'+field.get_attribute('aria-describedby'))).to_be_visible()
                expect(button(page,'Save profile')).to_be_disabled()
                check('English storage examples and descriptions are not input values')
                expect(page.get_by_text(re.compile('For encrypted transport, require SMB3 encryption on the NAS'))).to_be_visible()
                snap(page,'25-smb-settings-en')
                page.set_viewport_size({'width':390,'height':844})
                check('English NAS settings on mobile',no_overflow(page))
                snap(page,'26-smb-settings-mobile-en')
                fixture.schedules=[{'profile':PROFILE,'state':'interrupted','enabled':False,'external':True,
                                    'hours':6,'keep':1,'archives':[{'name':FULL['name'],'sha256':DIGEST,'remote':True},
                                    {'name':fixture.full[1]['name'],'sha256':'f'*64,'remote':True}]}]
                tab(page,'Automation')
                expect(page.get_by_text(re.compile('Compare Schedule details with the files on the NAS'))).to_be_visible()
                page.get_by_text('Schedule details',exact=True).click()
                expect(page.get_by_text(f'SHA-256 {DIGEST}',exact=True)).to_be_visible()
                snap(page,'27-interrupted-rotation-en')
                check('interrupted NAS rotation shows safe recovery steps and ledger hashes')
                check('no browser exceptions',not errors);check('no unhandled router or external requests',not fixture.unexpected)
                # Do not log request bodies containing recovery keys.
                (evidence/'browser-acceptance.json').write_text(json.dumps({'status':'PASS','checks':passed,'api_actions':[f'{m} {a}' for m,a,_ in fixture.requests],'screenshots':sorted(p.name for p in out.glob('*.png')),'scope':'LOCAL API FIXTURES / REAL SVELTE AND LOOPBACK UPLOAD'},ensure_ascii=False,indent=2),encoding='utf-8')
                context.close();browser.close()
    except BaseException:
        (evidence/'browser-acceptance.json').write_text(json.dumps({'status':'FAIL','passed':passed,'page_errors':errors,'unexpected':fixture.unexpected,'api_actions':[f'{m} {a}' for m,a,_ in fixture.requests]},ensure_ascii=False,indent=2),encoding='utf-8')
        raise
    finally:
        if server and server.poll() is None:
            server.terminate()
            try:server.wait(timeout=10)
            except subprocess.TimeoutExpired:server.kill();server.wait()
        for p in created:
            p.unlink(missing_ok=True)
    return len(passed)

if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--repo', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--evidence', type=Path, required=True)
    parser.add_argument('--node', default='node')
    parser.add_argument('--chromium', type=Path)
    args = parser.parse_args()
    args.evidence.mkdir(parents=True, exist_ok=True)
    acceptance(args.repo.resolve(), args.evidence.resolve(), args.node, args.chromium)
