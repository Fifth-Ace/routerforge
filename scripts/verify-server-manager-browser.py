import copy, json, re, sys, time, urllib.parse
from datetime import datetime, timezone, timedelta
from monitoring_browser_fixture import BASE_URL, fulfill_static
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

def browser_test(build, chrome, work, module_build=None):
    def ago(seconds=0):return (datetime.now(timezone.utc)-timedelta(seconds=seconds)).isoformat()
    model={'mode':'ready','installed':True,'mutations':[],'calls':[],'running':True,'autostart':True,'polling':False,'generation':7}
    device={'id':'fixture-nas','name':'Fixture NAS','kind':'nas','tags':['storage'],'enabled':True,'revision':1,'connections':[{'id':'fixture-http','adapterId':'http','protocol':'https','transport':'direct','purpose':'monitor','enabled':True}]}
    initial={'schemaVersion':1,'devices':[{k:v for k,v in device.items() if k!='connections'}],'connections':[{**device['connections'][0],'deviceId':device['id'],'endpoints':[{'id':'fixture-endpoint','host':'fixture.invalid','scheme':'https','scope':'external','port':443,'priority':0,'trustProfileRef':None}],'credentialRef':None,'timeoutMs':5000}],'checkPolicies':[],'policyObjects':[]}
    model['foundation']=copy.deepcopy(initial)
    item={'id':'server-manager','kind':'module','name':'RouterForge Server Module','category':'Monitoring','description':'Fixture catalogue only','source':'routerforge-official','managed':True,'installed':True,'enabled':False,'service_running':False,'lifecycle_managed':True,'version':'0.0.0~w4.2.local','service':'/opt/etc/init.d/S99routerforge-server-manager','detection':{'packages':['routerforge-server-manager']},'compatibility':{'status':'requirements'},'publisher':{'id':'routerforge','name':'RouterForge'},'trust':{'status':'official'},'actions':{'install':False,'update':False,'remove':False}}
    origin=BASE_URL
    module_enabled=module_build is not None
    served=[];transport_errors=[]
    def catalogue():
        rows=[]
        if model['installed'] or model.get('available'):
            row=dict(item,installed=model['installed'],service_running=model['running'],autostart=model['autostart'])
            if model.get('available') and not model['installed']:
                row.update(version='',actions={'install':True,'update':False,'remove':False},release={'version':'1~dev.r1.aaaaaaaaaaaa','channel':'dev'})
            rows=[row]
        if model.get('home'):
            rows.append(dict(item,id='monitoring',name='RouterForge Monitoring',installed=True,enabled=True,service_running=True,autostart=True))
        return {'modules':rows,'integrations':[],'read_only':True,'package_management_enabled':False,'phase':'fixture','release':{'channel':'dev','target':'aarch64-3.10'}}
    def terminal_route(ws):
        parsed=urllib.parse.urlsplit(ws.url);query=urllib.parse.parse_qs(parsed.query)
        native='/management-' in ws.url
        expected=model['native_connection'] if native else model['ssh_fixture_id']
        assert model.get('secure') and query['connectionId']==[expected] and query['etag']==['fixture-etag'],query
        if native:
            assert model.get('native_tools');model.setdefault('native_tool_calls',[]).append('terminal')
        assert set(query)=={'connectionId','etag','cols','rows'} and 2<=int(query['cols'][0])<=300 and 2<=int(query['rows'][0])<=150,query
        assert native or model.get('profile_revision'), 'terminal requires stored profile'
        model.setdefault('terminal_calls',[]).append(query)
        def message(value):
            if isinstance(value,bytes):model['terminal_input'].extend(value)
            else:
                resize=json.loads(value);assert resize['type']=='resize' and 2<=resize['cols']<=300 and 2<=resize['rows']<=150,resize
        ws.on_message(message)
        ws.send(json.dumps({'state':'connected','error':''}));ws.send(b'fixture-shell$ ')
    def proxy_route(ws):
        query=urllib.parse.parse_qs(urllib.parse.urlsplit(ws.url).query)
        native='/management-' in ws.url
        expected=model['native_connection'] if native else model['ssh_fixture_id']
        assert model.get('secure') and query['connectionId']==[expected] and query['etag']==['fixture-etag'],query
        if native:
            assert model.get('native_tools');model.setdefault('native_tool_calls',[]).append('proxy')
        assert native or model.get('profile_revision')
        def message(value):
            assert isinstance(value,str)
            a=json.loads(value)
            if model.get('proxy_reject'):
                assert a=={'op':'list'},a
                model.setdefault('proxy_rejected_requests',[]).append(copy.deepcopy(a))
                ws.close(code=1011,reason='fixture RPC unavailable')
                return
            model.setdefault('proxy_requests',[]).append(a);op=a['op']
            if op in ('software-inventory','software-check-updates'):
                assert a=={'op':op},a
                data={'inventory':{'schemaVersion':1,'mode':'read_only','mutationsSupported':False,'scannedAt':'2026-12-04T00:00:00Z','updateSource':'local_apt_cache','truncated':False,'warnings':[],'rows':[{'name':'3x-ui','kind':'application','services':[{'name':'x-ui.service','state':'active','enablement':'enabled'}],'packages':[],'containers':[],'evidence':['systemd']},{'name':'Nginx','kind':'application','services':[],'packages':[{'name':'nginx','installed':'1.2','candidate':'1.3','update':'available_cache'}],'containers':[],'evidence':['dpkg']}]}}
                data['inventory']['rows'].append({'name':'fixture-oneshot.service','kind':'service','services':[{'name':'fixture-oneshot.service','state':'active','substate':'exited','enablement':'enabled'}],'packages':[],'containers':[],'evidence':['systemd']})
                if op=='software-check-updates':data['inventory']['rows'].append({'name':'RouterForge Server','kind':'application','services':[],'packages':[],'containers':[],'evidence':['revision_marker'],'revision':'a'*40,'channel':model.get('rfs_fixture_channel','dev'),'releaseCheck':{'state':'available','candidate':'b'*40,'checkedAt':'2026-12-04T00:00:00Z'}})
                data['inventory']['updateEngineVersion']=1
                data['inventory']['updateAvailable']=True
                job=model.get('software_update_job')
                if job and job['phase']=='queued':model['software_update_reopened']=True
                data['inventory']['rfsUpdate']=copy.deepcopy(job)
                data['inventory']['rfsUpdateHistory']=[dict(job,recordedSeconds=2.903,timeline=[],verification='target_verified',backupPrepared=None)] if job and job['phase']=='applied' else []
                package_job=model.get('software_package_job')
                if package_job and package_job['phase']=='queued':model['software_package_reopened']=True
                data['inventory']['packageEngineVersion']=1
                data['inventory']['packageAvailable']=True
                data['inventory']['packageInstallEnabled']=bool(model.get('software_package_enabled'))
                data['inventory']['aptCatalogVersion']=1
                data['inventory']['packageJob']=copy.deepcopy(package_job)
                if job:
                    data['inventory']['rows']=[r for r in data['inventory']['rows'] if r['name']!='RouterForge Server']
                    data['inventory']['rows'].append({'name':'RouterForge Server','kind':'application','services':[],'packages':[],'containers':[],'evidence':['revision_marker'],'revision':'b'*40 if job['phase']=='applied' else 'a'*40,'channel':model.get('rfs_fixture_channel','dev')})
                data['inventory']['managementVersion']=1
                data['inventory']['lastOperation']=None
                for item in data['inventory']['rows']:
                    if item['name']=='3x-ui':item['services'][0]['journal']=True
                    if item['name']=='Nginx':
                        item['packages'][0]['preview']=True
                        item['packages'][0]['installSupported']=bool(model.get('software_package_enabled'))
                        item['adapter']={'method':'apt','versionSource':'dpkg','components':[]}
                        if package_job and package_job['phase']=='applied':item['packages'][0].update(installed='1.3',candidate='1.3',update='current_cache',preview=False,installSupported=False)
                        item['services']=[{'name':'nginx.service','state':'active','substate':'running','enablement':'enabled','journal':True,'actions':['stop','restart']}]
            elif op=='software-update-plan':
                assert a=={'op':op},a
                data={'updatePlan':{'base':'a'*40,'target':'b'*40,'changed':['software_inventory.py','proxy_rpc.py'],'ciRunId':42,'expiresAt':int(__import__('time').time())+600,'token':'d'*64}}
            elif op=='software-update-start':
                assert a=={'op':op,'token':'d'*64,'confirm':True},a
                assert model.get('software_update_job') is None
                model['software_update_job']={'id':'e'*32,'phase':'queued','base':'a'*40,'target':'b'*40,'changed':['software_inventory.py','proxy_rpc.py'],'startedAt':1,'updatedAt':1,'error':None}
                data={'update':copy.deepcopy(model['software_update_job'])}
            elif op=='software-update-status':
                assert a=={'op':op},a
                assert model['software_update_job']['phase']=='queued'
                if model.get('software_update_reopened'):model['software_update_job']['phase']='applied';model['software_update_job']['updatedAt']=2
                data={'update':copy.deepcopy(model['software_update_job'])}
            elif op=='software-apt-catalog':
                assert a=={'op':op,'action':'0'},a
                data={'aptCatalog':{'schemaVersion':1,'page':0,'pageSize':40,'total':2,'rows':[{'name':'bash','installed':'5.1','candidate':'5.2','architecture':'amd64','update':'available_cache','preview':True,'installSupported':False},{'name':'nginx','installed':'1.2','candidate':'1.3','architecture':'amd64','update':'available_cache','preview':True,'installSupported':bool(model.get('software_package_enabled'))}],'skipped':0,'cacheAvailable':True,'updateSource':'local_apt_cache'}}
            elif op=='software-package-plan':
                assert a=={'op':op,'name':'nginx'},a
                data={'packagePlan':{'name':'nginx','installed':'1.2','candidate':'1.3','architecture':'amd64','changes':[{'operation':'Inst','package':'nginx'}],'service':'nginx.service','serviceState':'active','expiresAt':int(__import__('time').time())+600,'token':'f'*64,'disruptive':True,'rollbackAutomatic':False}}
            elif op=='software-package-start':
                assert a=={'op':op,'name':'nginx','token':'f'*64,'confirm':True},a
                assert model.get('software_package_job') is None
                model['software_package_job']={'id':'f'*32,'name':'nginx','installed':'1.2','candidate':'1.3','phase':'queued','startedAt':1,'updatedAt':1,'error':None,'backupPrepared':False,'observedVersion':None}
                data={'packageJob':copy.deepcopy(model['software_package_job'])}
            elif op=='software-package-status':
                assert a=={'op':op},a
                assert model['software_package_job']['phase']=='queued'
                if model.get('software_package_reopened'):model['software_package_job'].update(phase='applied',updatedAt=2,backupPrepared=True,observedVersion='1.3')
                data={'packageJob':copy.deepcopy(model['software_package_job'])}
            elif op=='software-journal':
                assert a=={'op':op,'name':'x-ui.service'},a
                data={'journal':{'name':'x-ui.service','text':'fixture journal entry','limited':True,'sensitive':True}}
            elif op=='software-apt-plan':
                assert a in ({'op':op,'name':'nginx'},{'op':op,'name':'bash'}),a
                name=a['name'];data={'aptPlan':{'name':name,'installed':'1.2' if name=='nginx' else '5.1','candidate':'1.3' if name=='nginx' else '5.2','changes':[{'operation':'Inst','package':name}],'simulationOnly':True}}
            elif op=='software-service-plan':
                assert a=={'op':op,'name':'nginx.service','action':'restart'},a
                data={'servicePlan':{'name':'nginx.service','action':'restart','state':'active','substate':'running','expiresAt':int(__import__('time').time())+120,'token':'c'*64,'disruptive':True,'configCheck':True,'applied':False}}
            elif op=='software-service-apply':
                assert a=={'op':op,'name':'nginx.service','action':'restart','token':'c'*64,'confirm':True},a
                data={'operation':{'name':'nginx.service','action':'restart','state':'applied','observedState':'active'}}
            elif op=='list':data={'profiles':copy.deepcopy(model.get('proxy_profiles',[])),'recoveryRequired':False}
            elif op=='inventory':data={'inventory':{'services':{'nginx':{'binaryPresent':True,'serviceState':'active'}},'nginx':{'state':'parsed','servers':[{'source':'/etc/nginx/conf.d/fixture.conf','names':['fixture.invalid'],'listen':[{'address':'127.0.0.1:8080','tls':False}],'routes':[],'certificates':[]}],'warnings':[]},'tcpListeners':['127.0.0.1:8080']}}
            elif op=='plan':
                assert a['action']=='upsert' and a['profile']['name']=='rf-fixture' and a['profile']['hosts'][0]['domain']=='proxy.fixture.invalid',a
                model['proxy_plan']=copy.deepcopy(a);data={'token':'a'*64,'diff':'+fixture-plan','fullReload':True,'publicListener':False,'applied':False}
            elif op=='apply':
                assert a['confirm'] is True and a['ackFullReload'] is True and a['token']=='a'*64,a
                assert a['profile']==model['proxy_plan']['profile'],a
                model['proxy_profiles']=[{'schemaVersion':2,'enabled':True,'spec':copy.deepcopy(a['profile'])}];data={'state':'applied','name':a['name'],'action':a['action']}
            else:raise AssertionError(a)
            ws.send(json.dumps({'schemaVersion':1,'ok':True,'data':data}).encode('utf-8'));ws.send(json.dumps({'state':'closed','error':''}))
        ws.on_message(message);ws.send(json.dumps({'state':'connected','error':''}))
    def backup_route(ws):
        query=urllib.parse.parse_qs(urllib.parse.urlsplit(ws.url).query)
        assert model.get('secure') and query['connectionId']==[model['ssh_fixture_id']] and query['etag']==['fixture-etag'],query
        assert model.get('profile_revision')
        assert urllib.parse.urlsplit(ws.url).scheme==('ws' if model.get('local_http') else 'wss'),ws.url
        transfer={}
        def message(value):
            if value=='ping':return
            if isinstance(value,bytes):
                assert transfer.get('mode')=='upload' and 0<len(value)<=16384
                transfer['data'].extend(value)
                n=len(transfer['data']);assert n<=transfer['size']
                if n%1048576==0 or n==transfer['size']:
                    ws.send(json.dumps({'state':'ack','size':n}))
                if n==transfer['size']:
                    assert bytes(transfer['data'])==model['portable_wire']
                    model['portable_catalog'].append(dict(model['portable_catalog'][0],id='f'*32))
                    ws.send(json.dumps({'state':'closed','error':''}))
                return
            if value=='ack':
                assert transfer.get('mode')=='download'
                wire=model['portable_wire'];start=transfer['sent']
                if start==len(wire):ws.send(json.dumps({'state':'closed','error':''}));return
                end=min(start+1048576,len(wire))
                for offset in range(start,end,16384):ws.send(wire[offset:min(offset+16384,end)])
                transfer['sent']=end;return
            a=json.loads(value);action=a['action'];model.setdefault('backup_calls',[]).append(action)
            if action=='capabilities': data={'schema':1,'configuration':1,'restic_available':True,'sftp_management':1,'nas_management':1,'nas_tools':{'smb':True,'nfs':True},'bare_metal_restore':False,'portable_rff':2,'portable_storage':1,'portable_ready':True,**({'direct_rff':1,'full_server_capture':1} if model.get('backup_direct') else {})}
            elif action=='portable-list':
                assert a['storage'] in ('server','nas:nas-fixture'),a
                data=copy.deepcopy([x for x in model['portable_catalog'] if x['storage']==a['storage']])
            elif action=='portable-export-start':
                assert '/backup-credentials/ws?' in ws.url
                assert a=={'action':'portable-export-start','profile':'fixture-store','snapshot':'a'*64,'compression':'balanced','key':None,'storage':'nas:nas-fixture'},a
                data={'id':'9'*32,'state':'running','operation':'portable-export','profile':'fixture-store','storage':a['storage'],'created':ago()}
                model['backup_runs'].insert(0,copy.deepcopy(data));model['portable_export_pending']=True
            elif action=='portable-import':
                assert '/backup-credentials/ws?' in ws.url and a=={'action':'portable-import','size':len(model['portable_wire']),'key':None,'storage':'nas:nas-fixture'}
                transfer.update(mode='upload',size=a['size'],data=bytearray());ws.send(json.dumps({'state':'ready','size':a['size']}));return
            elif action=='sftp-probe':
                assert '/backup/ws?' in ws.url and a['spec']=={'host':'nas.example','port':22022}
                data=[{'algorithm':'ssh-ed25519','fingerprint':'SHA256:'+'A'*43}]
            elif action=='sftp-browse':
                assert '/backup-credentials/ws?' in ws.url
                assert a['spec']['credentials']=={'host':'nas.example','port':22022,'username':'fixture-user','auth':'password','secret':'fixture-sftp','fingerprint':'SHA256:'+'A'*43}
                path=a['spec']['path']; assert path in ('/','/Backups'),path
                data={'path':path,'directories':['Backups'] if path=='/' else ['Server']}
            elif action=='profiles':data=[{'id':'fixture-store','repository':'/srv/backups','backend':'local','mount':None}]+([copy.deepcopy(model['backup_nas'])] if model.get('backup_nas') else [])+([copy.deepcopy(model['backup_sftp'])] if model.get('backup_sftp') else [])+([copy.deepcopy(model['backup_rff'])] if model.get('backup_rff') else [])
            elif action=='tasks':data=copy.deepcopy(model['backup_tasks'])
            elif action=='profile-add':
                assert '/backup-credentials/ws?' in ws.url,'NAS_CREDENTIAL_ROUTE_REQUIRED'
                spec=a['spec']
                if spec.get('format')=='rff':
                    assert spec=={'id':'rff-fixture','backend':'local','repository':'/srv/rff','mount':None,'password':'','initialize':True,'credentials':None,'format':'rff'},spec
                    data={'id':spec['id'],'backend':'local','repository':spec['repository'],'mount':None,'format':'rff'};model['backup_rff']=copy.deepcopy(data)
                elif spec['backend']=='sftp':
                    assert spec=={'id':'DSNAS','backend':'sftp','repository':'/Backups/Restic','mount':None,'password':'fixture-restic','initialize':True,'credentials':{'host':'nas.example','port':22022,'username':'fixture-user','auth':'password','secret':'fixture-sftp','fingerprint':'SHA256:'+'A'*43}},'SFTP_SPEC_MISMATCH'
                    data={'id':spec['id'],'backend':'sftp','repository':'sftp:rfs-fixture:/Backups/Restic','mount':None,'sftp':{'host':'nas.example','port':22022,'username':'fixture-user','auth':'password','fingerprint':'SHA256:'+'A'*43}};model['backup_sftp']=copy.deepcopy(data)
                else:
                    assert spec=={'id':'nas-fixture','backend':'smb','repository':'//nas.example/backups','mount':'rfs-fixture','password':'fixture-restic','initialize':True,'credentials':{'username':'fixture-user','password':'fixture-smb','domain':''}},'NAS_SPEC_MISMATCH'
                    data={'id':spec['id'],'backend':'local','repository':'/mnt/routerforge-server/nas-fixture/rfs-fixture','mount':'/mnt/routerforge-server/nas-fixture','nas':{'backend':'smb','source':'//nas.example/backups','folder':'rfs-fixture'}};model['backup_nas']=copy.deepcopy(data)
            elif action=='scheduler-status':data={'enabled':False,'active':False,'installed':False}
            elif action=='task-save':
                if a['spec'].get('format')=='rff':
                    assert a['spec']=={'id':'FULL','profile':'rff-fixture','mode':'full','paths':[],'sqlite':[],'postgresql':[],'mysql':[],'schedule':'daily','retention':{'last':7},'format':'rff','compression':'maximum','encrypted':False,'key':None,'max_age_days':0},a
                    assert '/backup/ws?' in ws.url
                else:
                    assert a['spec']=={'id':'fixture-new','profile':'fixture-store','mode':'config','paths':[],'sqlite':[],'postgresql':[],'mysql':[],'schedule':'manual','retention':{'last':1,'hourly':0,'daily':0,'weekly':0,'monthly':0}},a
                data=dict(a['spec'],identity='c'*32,schedule_since=0);model['backup_tasks'].append(copy.deepcopy(data))
            elif action=='runs':data=copy.deepcopy(model['backup_runs'])
            elif action=='run':
                data=next(x for x in model['backup_runs'] if x['id']==a['id'])
                if data['operation']=='portable-export' and model.get('portable_export_pending'):
                    model['portable_export_pending']=False;data.update(state='success',result_archive='e'*32)
                    model['portable_catalog']=[{'id':'e'*32,'bytes':len(model['portable_wire']),'snapshot':{'time':ago()},'format':{'profile':'balanced','encrypted':False},'storage':'nas:nas-fixture'}]
                elif model.get('backup_finish') and data['state']=='running':data.update(state='success',result_snapshot='a'*64,progress={'percent_done':1,'bytes_done':1024,'total_bytes':1024})
                data=copy.deepcopy(data)
            elif action=='start':
                if a['task']=='FULL':
                    assert model.get('backup_direct'),a
                    data={'id':'f'*32,'state':'running','operation':'backup','profile':'rff-fixture','task':{'id':'FULL','format':'rff'},'created':ago(),'progress':{'message_type':'rff_progress','phase':'pack','phases':['prepare','scan','pack','verify','upload','readback','hash','publish','rotate'],'phase_seconds':12,'run_seconds':18,'entries':320,'archive_bytes':1024}}
                    model['backup_runs'].insert(0,copy.deepcopy(data))
                else:
                    assert a=={'action':'start','task':'fixture-task'} and not model['backup_runs'],a
                    data={'id':'b'*32,'state':'running','operation':'backup','profile':'fixture-store','task':{'id':'fixture-task'},'created':ago(),'progress':{'percent_done':.5,'bytes_done':512,'total_bytes':1024}}
                    model['backup_runs']=[copy.deepcopy(data)]
            elif action=='snapshots':
                assert a=={'action':'snapshots','profile':'fixture-store'},a
                data=[{'id':'a'*64,'time':ago(),'hostname':'fixture-vps','paths':['/etc']}]
            elif action=='restore':
                assert a=={'action':'restore','profile':'fixture-store','snapshot':'a'*64},a
                data={'id':'d'*32,'state':'success','operation':'restore','profile':'fixture-store','created':ago(),'result_target':'/var/lib/routerforge-server/backup-engine/restores/fixture'}
                model['backup_runs'].insert(0,copy.deepcopy(data))
            else:raise AssertionError(a)
            ws.send(json.dumps({'ok':True,'result':data}).encode('utf-8'));ws.send(json.dumps({'state':'closed','error':''}))
        ws.on_message(message);ws.send(json.dumps({'state':'connected','error':''}))
    def sftp_route(ws):
        query=urllib.parse.parse_qs(urllib.parse.urlsplit(ws.url).query)
        native='/management-' in ws.url
        expected=model['native_connection'] if native else model['ssh_fixture_id']
        assert model.get('secure') and query['connectionId']==[expected] and query['etag']==['fixture-etag'],query
        if native:
            assert model.get('native_tools');model.setdefault('native_tool_calls',[]).append('sftp')
        model.setdefault('sftp_calls',[]).append(query)
        upload=None
        def finish_upload(u,send):
            import hashlib
            directory,name=u['path'].rsplit('/',1);fs=model['sftp_fs'][directory]
            extra={}
            if u.get('edit'):
                backup='.routerforge-backup-'+'a'*32;assert backup not in fs
                fs[backup]=fs[name];extra={'path':directory+'/'+backup,'revision':hashlib.sha256(u['data']).hexdigest()}
            fs[name]=u['data'];send(u['id'],'done',**extra)
        def message(value):
            nonlocal upload
            def send(ident,kind,**extra):ws.send(json.dumps({'id':ident,'type':kind,**extra}))
            if isinstance(value,bytes):
                assert upload is not None
                upload['data']+=value;assert len(upload['data'])<=upload['size']
                send(upload['id'],'progress',bytes=len(upload['data']),size=upload['size'])
                if len(upload['data'])==upload['size']:
                    finish_upload(upload,send);upload=None
                return
            a=json.loads(value);ident=a['id'];op=a['op'];model['sftp_ops'].append(op);model['sftp_requests'].append(a)
            fs=model['sftp_fs'];path=a.get('path') or '/root'
            if op=='list':
                if path not in fs:send(ident,'error',error='SFTP_NOT_FOUND');return
                send(ident,'meta',path=path)
                for name,data in fs[path].items():send(ident,'entry',entry={'name':name,'kind':'directory' if data is None else 'file','size':len(data) if data is not None else 0,'mode':'755' if data is None else '644','modified':'2026-12-03T12:00:00Z'})
                send(ident,'done')
            elif op in ('read','hash'):
                directory,name=path.rsplit('/',1);data=fs[directory][name]
                if op=='read':
                    send(ident,'meta',size=len(data))
                    if data:ws.send(data)
                import hashlib
                send(ident,'done',size=len(data),revision=hashlib.sha256(data).hexdigest())
            elif op in ('upload','edit'):
                import hashlib
                directory,name=path.rsplit('/',1)
                if op=='edit':
                    if name not in fs[directory] or hashlib.sha256(fs[directory][name]).hexdigest()!=a['revision']:send(ident,'error',error='SFTP_EDIT_CONFLICT');return
                elif name in fs[directory]:send(ident,'error',error='SFTP_EXISTS');return
                upload={'id':ident,'size':a['size'],'data':b'','path':path,'edit':op=='edit'};send(ident,'ready',size=a['size'])
                if a['size']==0:finish_upload(upload,send);upload=None
            elif op in ('copy','rename'):
                directory,name=path.rsplit('/',1);target,target_name=a['dest'].rsplit('/',1)
                if target_name in fs[target]:send(ident,'error',error='SFTP_EXISTS');return
                data=fs[directory][name];assert data is not None
                fs[target][target_name]=data
                if op=='rename':del fs[directory][name]
                elif data:send(ident,'progress',bytes=len(data),size=len(data))
                send(ident,'done')
            else:raise AssertionError(op)
        ws.on_message(message);ws.send(json.dumps({'state':'connected','error':''}))
    def route(r):
        url=r.request.url;path=urllib.parse.urlsplit(url).path;method=r.request.method
        if not url.startswith(origin+'/'):
            transport_errors.append('OUTSIDE_FIXTURE_ORIGIN '+url);r.abort();return
        module_prefix='/api/modules/server-manager/ui/'
        if path.startswith(module_prefix):
            if module_build is None or not module_enabled:
                r.fulfill(status=404,body='Server Manager module fixture not installed')
                return
            logical=path[len(module_prefix):]
            candidate=(module_build/logical).resolve()
            root=module_build.resolve()
            if root not in candidate.parents and candidate != root or not candidate.is_file():
                r.fulfill(status=404,body='Server Manager module asset unavailable')
            else:
                r.fulfill(status=200,path=str(candidate));served.append('module-ui/'+logical)
            return
        if not path.startswith('/api/'):
            try:
                if path in ('/','/server-hub','/server-hub/','/apps','/apps/','/integrations','/integrations/') and method=='GET':
                    r.fulfill(status=200,content_type='text/html; charset=utf-8',path=str(build/'index.html'));served.append('index.html')
                else:fulfill_static(r,build,served,origin=origin)
            except Exception as e:
                transport_errors.append(str(e));r.fulfill(status=404,body='Fixture asset unavailable')
            return
        model['calls'].append(path)
        status=200;v={}
        if path=='/api/modules/server-manager/rfs-credential' and model.get('unified_fixture'):
            assert model.get('secure') and method=='POST'
            request=json.loads(r.request.post_data);assert request['connectionId']=='fixture-http' and request['confirm']=='fixture-http' and request['etag']=='fixture-etag',request
            assert request['action']=='save-unified' and request['token'] in ('U'*43,'R'*43)
            row=model['foundation']['connections'][0];universal=request['token']=='U'*43
            row.update(credentialConfigured=True,managementConfigured=universal,unifiedToken=universal)
            model.setdefault('unified_actions',[]).append('universal' if universal else 'monitor')
            # This route is complete: do not fall through to the generic POST rejection.
            r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':True}));return
        elif path.startswith('/api/modules/server-manager/management-'):
            if path.endswith('management-backup') and json.loads(r.request.post_data)['request']['action']=='management-status':
                data={'fullAccess':model.get('full_access',True)}
                r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':True,'result':data}));return
            assert model.get('native_management') and model.get('secure') and method=='POST',path
            if path.endswith('management-backup'):
                request=json.loads(r.request.post_data);assert request['connectionId']=='fixture-http' and request['etag']=='fixture-etag',request
                a=request['request'];action=a['action'];model['native_calls'].append(action)
                if action=='migration-capabilities':
                    if model.pop('migration_legacy',False):
                        r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':False,'error':'INVALID_RPC_ACTION_OR_FIELDS'}));return
                    data={'version':1,'ssh':True,'token':True}
                elif action=='migration-status':
                    if model.get('mig_status_delay'):
                        time.sleep(model['mig_status_delay'])
                    if model.get('mig_status_failures',0)>0:
                        model['mig_status_failures']-=1
                        r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':False,'error':'MIGRATION_UNAVAILABLE'}));return
                    if model.get('mig_offline'):
                        r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':False,'error':'MIGRATION_UNAVAILABLE'}));return
                    state=model.get('mig_state','idle')
                    locked=state not in ('idle','timeout','connected','cancelled')
                    phase=dict(timeout='idle',connected='idle',blocked='inventory',running='initial',paused='initial',success='done',partial='done').get(state,state)
                    actions=dict(blocked=['check','cancel','resume'],running=['pause','stop'],paused=['resume','stop'],ready=['start','cancel'],partial=['retry','return'],success=['return','finalize']).get(state,['check','prepare'])
                    task=dict(streaming=True,run='d'*32,op='check' if not locked else 'prepare',connected=state=='connected')
                    if model.get('mig_request_id'):task['requestId']=model['mig_request_id']
                    if state=='timeout':task.update(error='MIGRATION_SSH_TIMEOUT')
                    if state=='blocked':task.update(error='Ubuntu 24.04 x86_64 required')
                    if state=='paused':task.update(error='MIGRATION_INTERRUPTED')
                    host=dict(os='ubuntu',arch='x86_64',version='24.04',compatible=True,kernel='6.8.0',memory=dict(MemTotal=4096),applications=['nginx'])
                    hosts=dict(source=dict(host,ipv4=['192.0.2.1']),destination=dict(host,ipv4=['192.0.2.2']))
                    if state=='blocked':hosts['destination'].update(compatible=False,version='22.04')
                    else:hosts['destination'].update(version='26.04')
                    if state=='component':
                        phase='prepare';task.update(error='COMPAT_WHEEL / example==1.0');actions=['resume','cancel']
                    disk=dict(total=100*1024**3,used=60*1024**3,free=40*1024**3,reclaimable=12*1024**3,estimatedPeak=90*1024**3,existing=20*1024**3,incoming=2048,staging=0,published=40*1024**3,rollback=2*1024**3,temporary=0,managedSwap=4*1024**3) if locked else None
                    summary=dict(hosts=hosts,planned=2048,prepared=phase in ('ready','done'),accepted=state=='success',reportReady=phase=='done',sshChecked=True,restored=['nginx.service'],restoredCount=1,disk=disk,downtimeSeconds=17) if locked else {}
                    if state=='paused':summary['apt']=dict(phase='checked',available=12,replacements=['dnsutils → bind9-dnsutils'],warnings=['legacy-meta'],missing=[])
                    data=dict(adaptive=True,speed=model.get('mig_speed','auto'),defer=True,supported=dict(versions=['24.04','26.04']),id='b'*32 if locked else None,phase=phase,active=state=='running',actions=actions,mode='ssh',host='source.test',user='root',port=22,
                              sourceState='restored' if phase=='done' else 'unknown',destinationState='verified' if state=='success' else 'unverified',elapsed=42,task=task,summary=summary,
                              steps=[dict(phase='inventory',status='failed' if state=='blocked' else 'success',seconds=3)] if locked else [],log=[phase])
                    if state=='deferred':data.update(actions=['activate','cancel'],sourceState='restored',destinationState='deferred')
                    if state=='running':
                        stats=dict(mode='transfer',workers=4,selected=4,percent=43,bytes=1000,total=2325,speed='2.4MB/s',average=1234567,files=17,processed=32,entries=51,eta=73,lastActivity=1700000000)
                        data.update(transfer=stats,events=[dict(stats,at=1700000000)],sourceState='unchanged',destinationState='staging')
                        if model.get('sync_mode'):data['transfer']=dict(mode=model['sync_mode'],age=32)
                    if state=='finalized':
                        data=dict(adaptive=True,speed='auto',defer=True,supported=dict(versions=['24.04','26.04']),id=None,phase='idle',active=False,actions=['check','prepare'],mode='ssh',host='',user='root',port=22,source='',sourceState='unchanged',destinationState='unchanged',elapsed=0,task={},summary={},steps=[],log=[],outcome='idle',finalized=True,history=[dict(id='b'*32,source='Source VPS',destination='Fixture NAS',startedAt=1700000000,technicalEndedAt=1700000042,endedAt=1700000100,duration=42,technicalDuration=42,acceptanceWaitSeconds=58,plannedBytes=4096,dataBytes=2048,result='accepted',summary=dict(verification='passed'),finalization=dict(applicationsConfirmed=True,sshConfirmed=True,dnsState='deferred',cleanupChoice='keep'),report='fixture final migration report')])
                    elif state not in ('timeout','blocked','component'):data.update(outcome=state)
                elif action.startswith('migration-'):
                    if action=='migration-finalize':
                        assert a['id']=='b'*32 and a['applicationsConfirmed'] and a['sshConfirmed'] and a['dnsState']=='deferred' and a['cleanupChoice']=='keep' and a['sourceName']=='source.test' and a['destinationName']=='Fixture NAS',a
                        model['mig_state']='finalized';data={'finalized':True}
                    elif action in ('migration-stop','migration-pause'):assert a==dict(action=action,id='b'*32,run='d'*32)
                    else:
                        assert a['host']=='source.test' and a['password']=='sample-credential'
                        ident=a['requestId'];assert len(ident)==32 and all(ch in 'abcdef0123456789' for ch in ident)
                        model['mig_request_id']=ident
                    if action in ('migration-resume','migration-prepare','migration-start','migration-retry'):
                        assert a['defer'] is True
                        model['mig_speed']=a['speed']
                    if action!='migration-finalize':
                        assert action=='migration-'+model['mig_action']
                        model['mig_state']=model['mig_next'];data={'running':True}
                    if model.pop('mig_drop_reply',False):
                        r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':False,'uncertain':True,'error':'RFS_MANAGEMENT_OUTCOME_UNKNOWN'}));return
                elif action=='capabilities':
                    data={'schema':1,'configuration':1,'restic_available':bool(model.get('native_restic',False)),'direct_rff':1,'portable_rff':2,'portable_storage':1,'portable_ready':True,'sftp_management':1,'backup_lifecycle':int(model.get('native_lifecycle',True)),'full_server_capture':1,'recovery_jobs':int(model.get('native_recovery',False))}
                    if model.get('native_deploy'):data.update(recovery_deploy=1,recovery_environment=1,recovery_cleanup=1)
                    if model.get('native_shared'):data.update(shared_storage=1,dependency_install=1,dependency_available={'suite':bool(model.get('native_restic',False)),'restic':bool(model.get('native_restic',False)),'rff':True,'smb':True,'nfs':True,'sftp':True})
                elif action=='shared-storage-list':
                    assert model.get('native_shared');data={'profiles':copy.deepcopy(model.get('common_profiles',[])),'sources':[{'id':'source-fixture','name':'Source VPS'}]}
                elif action=='shared-storage-source':
                    assert model.get('native_shared') and a['source']=='source-fixture';data=[copy.deepcopy(model['common_fixture'])]
                elif action=='shared-storage-import':
                    assert model.get('native_shared') and a=={'action':'shared-storage-import','source':'source-fixture','profile':'DSNAS'};data=copy.deepcopy(model['common_fixture']);model['common_profiles']=[data]
                elif action=='shared-storage-connect':
                    assert model.get('native_shared') and a=={'action':'shared-storage-connect','id':'common-fixture','profile':'ImportedNAS','path':'/Backups/DS1','initialize':False},a
                    data={'id':'ImportedNAS','format':'rff','backend':'sftp','repository':'sftp:rfs-fixture:/Backups/DS1','sftp':{'host':'nas.example','port':22022,'username':'fixture-user','auth':'password','fingerprint':'SHA256:'+'A'*43}};model['native_profiles'].append(copy.deepcopy(data))
                elif action=='dependency-install':
                    assert model.get('native_shared') and a=={'action':'dependency-install','name':'suite'},a
                    model['native_run']={'id':'6'*32,'state':'running','operation':'dependency-install','profile':'suite','created':ago(),'log_tail':'PHASE: APT INSTALL restic'};data=copy.deepcopy(model['native_run'])
                elif action=='profiles':data=copy.deepcopy(model.get('native_profiles',[{'id':'native-rff','backend':'local','repository':'/srv/rff','format':'rff'}]))
                elif action=='tasks':data=copy.deepcopy(model.get('native_tasks',[]))
                elif action=='profile-update':
                    spec=a['spec'];row=next(p for p in model['native_profiles'] if p['id']==spec['id']);assert spec['id']=='DSNAS' and spec['credentials']['secret']=='' and spec['repository']=='/Backups/New/DS1',spec
                    row.update(label=spec['label'],repository='sftp:rfs-fixture:'+spec['repository']);data=copy.deepcopy(row)
                elif action=='profile-check':data={'id':a['id'],'checked':True}
                elif action=='profile-enable':
                    row=next(p for p in model['native_profiles'] if p['id']==a['id']);row['enabled']=a['enabled'];data=copy.deepcopy(row)
                elif action=='task-enable':
                    row=next(t for t in model['native_tasks'] if t['id']==a['id']);row['enabled']=a['enabled'];data=copy.deepcopy(row)
                elif action=='task-delete':
                    model['native_tasks']=[t for t in model['native_tasks'] if t['id']!=a['id']];data={'id':a['id'],'deleted':True}
                elif action=='profile-remove':
                    assert not any(t['profile']==a['id'] for t in model['native_tasks']);model['native_profiles']=[p for p in model['native_profiles'] if p['id']!=a['id']];data={'id':a['id'],'removed':True}
                elif action=='scheduler-status':data={'installed':True,'enabled':False,'active':False}
                elif action=='runs':data=[copy.deepcopy(x) for x in (model.get('native_deploy_run'),model.get('native_run')) if x]
                elif action=='run':
                    row=next((x for x in (model.get('native_deploy_run'),model.get('native_run')) if x and x['id']==a['id']),None);assert row,a
                    data=copy.deepcopy(row)
                    if model.get('native_hold_poll'):
                        model['native_hold_poll']=False;model['native_held_route']=(r,copy.deepcopy(data));return
                elif action=='cancel':
                    assert model.get('native_run') and a=={'action':'cancel','id':model['native_run']['id']},a
                    assert model['native_run']['state']=='running'
                    model['native_run'].update(state='cancelled',finished=ago());data=copy.deepcopy(model['native_run'])
                elif action=='portable-list':data=[{'id':'e'*32,'bytes':len(model['portable_wire']),'task_id':'FULL','snapshot':{'time':ago(),'type':'server-direct-backup-v1','paths':['/']},'format':{'profile':'balanced','encrypted':False},'storage':a.get('storage','server')}]
                elif action=='recovery-deploy-plan':
                    assert model.get('native_deploy') and a=={'action':'recovery-deploy-plan','stage':'7'*32},a
                    data={'schema':1,'stage':'7'*32,'archive':'e'*32,'source_os':{'ID':'ubuntu','VERSION_ID':'24.04'},'target_os':{'ID':'ubuntu','VERSION_ID':'26.04'},'items':[{'id':'1'*24,'kind':'data','name':'/srv/app','state':'ready','account':None},{'id':'2'*24,'kind':'compose','name':'app','state':'ready','depends':['1'*24],'files':['/srv/app/compose.yml']},{'id':'3'*24,'kind':'data','name':'/opt/conflict','state':'TARGET_EXISTS'}],'not_migrated':['systemd: custom.service'],'not_migrated_count':1,'whole_system':False,'mode':'server-environment','digest':'d'*64}
                    data['items'].extend([{'id':'4'*24,'kind':'package','name':'jq','state':'ready','source_version':'1.7'},{'id':'5'*24,'kind':'postgresql','name':'application','state':'ready'},{'id':'6'*24,'kind':'unit','name':'app.service','state':'ready','depends':['1'*24],'enabled':True},{'id':'a'*24,'kind':'merge','name':'/var/www/html','state':'ready','policy':'missing-only'},{'id':'b'*24,'kind':'container','name':'standalone','state':'ready','awg_action':'archive-dkms','image_mode':'overlay-rebuild','network_mode':'legacy-net','network_reconstructed':True,'network_defaults':True,'awg_adapted':True,'network_profiles':[{'name':'legacy-net','subnet':'172.29.55.0/24','gateway':'172.29.55.1'}],'default_select':False},{'id':'c'*24,'kind':'certificates','name':'/etc/letsencrypt','state':'ready'},{'id':'f'*24,'kind':'schedule','name':'/etc/cron.d/app','state':'ready','default_select':False}])
                    data['items'].extend([{'id':'d'*24,'kind':'grants','name':'db-permissions','state':'ready','default_select':False,'grants':[['reader','CONNECT']]},{'id':'e'*24,'kind':'apt-source','name':'vendor.list','state':'restored','default_select':False}])
                    data['items'].append(dict(id='0'*24,kind='schedule',name='/etc/systemd/system/app.timer',timer=True,stats_repair=True,enabled=True,state='ready',default_select=False))
                    if model.pop('hold_plan',False):
                        model['held_plan']=(r,data);return
                elif action=='recovery-deploy-start':
                    assert model.get('native_deploy') and a.get('stage')=='7'*32 and a.get('digest')=='d'*64 and set(a.get('items',[]))=={'1'*24,'2'*24},a
                    model['native_deploy_run']={'id':'9'*32,'state':'running','operation':'recovery-deploy','profile':'deployment','snapshot':'7'*32,'created':ago(),'progress':{'message_type':'rff_progress','phase':'deploy-data','phases':['deploy-preflight','deploy-dependencies','deploy-data','deploy-applications','deploy-verify'],'phase_seconds':2,'run_seconds':10}}
                    data=copy.deepcopy(model['native_deploy_run'])
                elif action=='recovery-stage-start':
                    assert model.get('native_recovery') and a=={'action':'recovery-stage-start','id':'e'*32,'storage':'server','key':None},a
                    model['native_run']={'id':'7'*32,'state':'running','operation':'recovery-stage','profile':'server','storage':'server','snapshot':'e'*32,'created':ago(),'progress':{'message_type':'rff_progress','phase':'recovery-extract','phases':['recovery-download','recovery-hash','recovery-inspect','recovery-extract'],'phase_seconds':2,'run_seconds':10,'total_bytes':1024,'bytes_done':512}}
                    data=copy.deepcopy(model['native_run'])
                else:raise AssertionError(a)
                r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':True,'result':data}));return
            q=urllib.parse.parse_qs(urllib.parse.urlsplit(url).query);assert q=={'connectionId':['fixture-http'],'etag':['fixture-etag']},q
            if path.endswith('management-download'):
                assert urllib.parse.parse_qs(r.request.post_data)=={'id':['e'*32],'storage':['server']}
                model['native_calls'].append('download');r.fulfill(status=200,headers={'Content-Type':'application/octet-stream','Content-Disposition':'attachment; filename="server-'+'e'*32+'.rff"','Content-Length':str(len(model['portable_wire']))},body=model['portable_wire']);return
            if path.endswith('management-import'):
                assert r.request.headers['x-rfs-rff-storage']=='server' and r.request.post_data_buffer==model['portable_wire']
                model['native_calls'].append('import');r.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':True,'result':{'id':'f'*32}}));return
            raise AssertionError(path)
        if path=='/api/modules/server-manager/backup/download':
            assert method=='POST' and model.get('secure')
            q=urllib.parse.parse_qs(urllib.parse.urlsplit(url).query);assert q['connectionId']==[model['ssh_fixture_id']] and q['etag']==['fixture-etag'],q
            assert urllib.parse.parse_qs(r.request.post_data)=={'id':['e'*32],'storage':['nas:nas-fixture']}
            model['backup_calls'].append('portable-download')
            r.fulfill(status=200,headers={'Content-Type':'application/octet-stream','Content-Disposition':'attachment; filename="server-'+'e'*32+'.rff"','Content-Length':str(len(model['portable_wire']))},body=model['portable_wire']);return
        if path=='/api/live-service':
            items=model.get('live_items',[])
            if method=='POST':
                request=json.loads(r.request.post_data)
                item=next(i for i in items if i['id']==request['id'])
                action=request['action']
                if action=='dismiss':assert item['type']=='NOTICE';item['dismissed']=True
                elif action=='apply':assert item['type']=='HOTFIX';item['applied']=True
                elif action=='rollback':assert item['applied'];item['applied']=False
                else:raise AssertionError(request)
            else:assert method=='GET'
            v={'preferences':{'enabled':True,'notifications':True,'policy':'manual'},'revision':3,'stale':False,'items':items,'history':model.get('live_history',[]),'integrated_core_fixes':['RF-LS02-BELL-001']}
        elif method=='POST' and path=='/api/catalog/refresh':v={'ok':True,'catalog':catalogue()}
        elif method=='POST' and path=='/api/apps/modules/lifecycle':
            body=json.loads(r.request.post_data);assert body['id']==body['confirm_id']=='server-manager';action=body['action'];model['mutations'].append(action)
            if action=='stop':model['running']=False
            elif action in ('start','restart'):model['running']=True
            elif action in ('autostart-on','autostart-off'):model['autostart']=action.endswith('-on')
            elif action in ('monitoring-on','monitoring-off'):model['polling']=action.endswith('-on')
            else:raise AssertionError(action)
            v={'ok':True}
        elif method=='POST' and path in ('/api/platform/foundation/preview','/api/platform/foundation/save'):
            body=json.loads(r.request.post_data);h=r.request.headers;assert h['if-match']=='"fixture-etag"' and h['x-rf-foundation']=='1';model['mutations'].append(path.rsplit('/',1)[1]);assert body['schemaVersion']==1
            if path.endswith('/preview'):model['preview']=body;v={'candidate':{'etag':'fixture-preview'}}
            else:
                assert h['x-rf-confirm']=='SAVE_DRAFT' and h['x-rf-preview']=='fixture-preview' and model['preview']==body;model['foundation']=body;model['generation']+=1;v={'current':{'etag':'fixture-etag','catalog':body,'generation':model['generation']}}
        elif method=='POST' and path=='/api/modules/server-manager/ssh-host-trust' and model.get('secure') and model.get('local_http'):
            request=json.loads(r.request.post_data);assert request['connectionId']==request['confirm']==model['ssh_fixture_id']
            action=request['action'];fp='SHA256:'+'A'*43
            if action=='forget':assert request['fingerprint']==fp;model['trust_state']='untrusted'
            elif action=='trust':assert request['fingerprint']==fp and model.get('trust_state')=='untrusted';model['trust_state']='match'
            else:assert action in ('status','probe') and not request['fingerprint']
            state=model.get('trust_state','trusted');v={'state':state,'enabled':True,'host':'ssh.example.org','port':2202}
            if state in ('trusted','match'):v.update(storedFingerprint=fp,storedAlgorithm='ssh-ed25519')
            if action=='probe' or action=='trust':v.update(observedFingerprint=fp,observedAlgorithm='ssh-ed25519')
        elif method=='POST' and path=='/api/modules/server-manager/manual-check' and model.get('secure'):
            request=json.loads(r.request.post_data);assert request['connectionId']==request['confirm'] and request['etag']=='fixture-etag'
            if request['connectionId']==model['ssh_fixture_id']:
                assert model['profile_revision'];v={'status':'up','at':ago(),'latencyMs':40,'resolution':'ok','tcp':'ok','trust':'match','credentials':'stored','authentication':'ok','session':'closed'}
            else:v={'status':'up','at':ago(),'latencyMs':14,'httpStatus':200}
        elif method=='POST' and path=='/api/modules/server-manager/ssh-credential' and model.get('secure'):
            request=json.loads(r.request.post_data);assert request['connectionId']==request['confirm']==model['ssh_fixture_id'] and request['etag']=='fixture-etag'
            action=request['action'];model['credential_actions'].append(action);fp='SHA256:'+'A'*43
            if action=='status':
                assert request['profile'] is None and not request['revision'] and not request['fingerprint']
                revision=model.get('profile_revision','');v={'state':'stored','enabled':True,'fingerprint':fp,'revision':revision,'method':'password' if revision=='a'*64 else 'private-key'} if revision else {'state':'empty','enabled':True,'fingerprint':fp}
            elif action=='save':
                assert request['fingerprint']==fp and request['revision']==model.get('profile_revision','')
                profile=request['profile'];assert profile['username']=='fixture-user'
                if profile['method']=='password':assert profile['password']=='fixture-password' and not profile['privateKey'] and not profile['passphrase']
                else:assert profile['method']=='private-key' and profile['privateKey'].startswith('-----BEGIN OPENSSH PRIVATE KEY-----') and profile['passphrase']=='fixture-passphrase' and not profile['password']
                model['profile_revision']=('a' if profile['method']=='password' else 'b')*64;v={'state':'stored','enabled':True,'method':profile['method'],'fingerprint':fp,'revision':model['profile_revision']}
            elif action=='remove':
                assert request['profile'] is None and request['revision']==model['profile_revision'] and not request['fingerprint'];model['profile_revision']='';v={'state':'removed','enabled':False}
            else:raise AssertionError('unexpected credential action')
        elif method!='GET':model['mutations'].append(method+' '+path);status=405;v={'error':'fixture read only'}
        elif path=='/api/modules/server-manager/local-access':v={'local_access':bool(model.get('local_http')) and bool(model.get('secure')), 'local_http':bool(model.get('local_http')) and bool(model.get('secure'))}
        elif path=='/api/auth/status':
            root_session=bool(model.get('secure')) and not bool(model.get('local_http'))
            v={'required':root_session, 'authenticated':True,'user':'root' if root_session else ''}
        elif path=='/api/catalog':v=catalogue()
        elif model.get('home') and path=='/api/platform':v={'model':'Fixture router','uptime_seconds':model.get('home_uptime',3600)}
        elif model.get('home') and path=='/api/modules/system/cpu':v={'cpus':[{'usage_pct':41}]}
        elif model.get('home') and path=='/api/modules/system/memory':v={'total_kb':102400,'used_kb':61440,'used_pct':60}
        elif model.get('home') and path=='/api/modules/thermal/sensors':v={'sensors':[{'role':'soc','name':'SoC','temp_c':59}]}
        elif path=='/api/platform/foundation/catalog':v={'current':{'etag':'fixture-etag','catalog':model['foundation'],'generation':model['generation']}}
        elif path=='/api/modules/server-manager/health':
            v={'id':'server-manager','api_version':1,'mode':'catalog-read-only','version':'0.0.0~w4.2.local','monitoring':True,'rfs_api':True,'rfs_management':bool(model.get('native_management')),'rfs_native_tools':bool(model.get('native_tools')),'ssh_host_trust':True,'ssh_credentials':True,'ssh_terminal':bool(model.get('secure')),'sftp':bool(model.get('secure')),'reverse_proxy':bool(model.get('secure')),'backup_engine':bool(model.get('secure')),'manual_checks':bool(model.get('secure')),'polling_enabled':model['polling']}
            if model['mode']=='unavailable' or not model['running']:status=503;v={'installed':model['installed'],'running':False}
        elif path=='/api/modules/server-manager/devices':
            if model['mode']=='error':status=503;v={'error':'CATALOG_UNAVAILABLE'}
            elif model['mode']=='bad-schema':v={'schemaVersion':99,'devices':[]}
            else:v={'schemaVersion':1,'generation':model['generation'],'devices':[] if model['mode']=='empty' else [{**d,'connections':[c for c in model['foundation']['connections'] if c['deviceId']==d['id']]} for d in model['foundation']['devices']]}
        elif path=='/api/modules/server-manager/checks':
            row={'status':'up','at':ago(),'latencyMs':14,'httpStatus':200}
            if model['foundation']['connections'][0]['adapterId']=='rfs-api':row.update(metrics={'cpuPercent':12.5,'memory':{'totalBytes':1073741824,'usedBytes':268435456},'filesystems':[{'mount':'/','totalBytes':1073741824,'usedBytes':536870912}],'network':[{'interface':'eth0','rxBps':1024,'txBps':2048,'rxBytes':1048576,'txBytes':2097152}],'swap':{'totalBytes':1073741824,'usedBytes':0},'uptimeSec':3600},observedAt=row['at'])
            history=[row]
            if 'metrics' in row:
                first=copy.deepcopy(row);first['at']=ago(330);first['observedAt']=first['at'];first['metrics']['cpuPercent']=81.3
                middle=copy.deepcopy(row);middle['at']=ago(30);middle['observedAt']=middle['at'];middle['metrics']['cpuPercent']=30.0
                history=[first,{'status':'down','at':ago(60),'latencyMs':3000},middle,row]
            v={'schemaVersion':1,'generation':model['generation'],'limited':False,'checks':[{'connectionId':'fixture-http','history':history,'freshUntil':ago(-60)}] if model['polling'] else []}
        elif path=='/api/release-notes/catalog':v={'releases':[]}
        else:v={'items':[],'jobs':[],'total':0}
        r.fulfill(status=status,content_type='application/json',body=json.dumps(v))
    try:
        with sync_playwright() as p:
            b=p.chromium.launch(**({'executable_path':str(chrome)} if chrome else {}),headless=True,args=['--disable-background-networking','--disable-component-update','--no-first-run','--disable-default-apps'])
            try:
                for locale in ('ru','en'):
                    model['live_history']=[{'id':ident,'action':action,'at':ago()} for ident,action in [('LS-APPLIED','applied'),('LS-ROLLBACK','rolled_back'),('LS-INTEGRATED','integrated'),('LS-WITHDRAWN','withdrawn'),('LS-SUPERSEDED','superseded'),('LS-INCOMPATIBLE','incompatible'),('RF-LS02-BELL-001','retired')]]
                    model['live_items']=[                        {'id':'LS-NOTICE','type':'NOTICE','title':{'ru':'Тест уведомления','en':'Notice fixture'},'message':{'ru':'Сообщение','en':'Message'},'dismissed':False,'applied':False},
                        {'id':'LS-HOTFIX','type':'HOTFIX','title':{'ru':'Тест исправления','en':'Hotfix fixture'},'message':{'ru':'Исправление','en':'Fix'},'target':{'module':'core'},'files':1,'bytes':1024,'dismissed':False,'applied':False}]
                    model.update(mode='ready',installed=True,available=False,running=True,autostart=True,polling=False,foundation=copy.deepcopy(initial),generation=7);start_mutations=len(model['mutations']);start_calls=len(model['calls']);ctx=b.new_context(viewport={'width':1280,'height':900},service_workers='block');ctx.route('**/*',route);ctx.add_init_script("if (window.top === window && ['http:', 'https:'].includes(window.location.protocol) && " + json.dumps([BASE_URL, 'http://192.168.10.1:2233', 'http://routerforge-denied.example']) + ".includes(window.location.origin)) { localStorage.setItem('routerforge.settings', JSON.stringify({locale:"+json.dumps(locale)+"})); localStorage.setItem('routerforge:announcement:server-intro:v1','dismissed'); }")
                    page=ctx.new_page();page.route_web_socket(re.compile(r'/api/modules/server-manager/(?:management-)?terminal/ws\?'),terminal_route);page.route_web_socket(re.compile(r'/api/modules/server-manager/(?:sftp|management-files)/ws\?'),sftp_route);page.route_web_socket(re.compile(r'/api/modules/server-manager/(?:management-)?proxy/ws\?'),proxy_route);page.route_web_socket(re.compile(r'/api/modules/server-manager/backup(?:-credentials)?/ws\?'),backup_route);errors=[];page.on('pageerror',lambda e:errors.append(str(e)));page.on('dialog',lambda d:d.accept())
                    def capture_sections(prefix):
                        # Force a fresh Core mount when toggling the fixture between
                        # the explicit legacy fallback and the packaged module.
                        page.goto('about:blank')
                        page.goto(origin+'/server-hub',wait_until='domcontentloaded')
                        pane=page.locator('.rf-server-hub-page')
                        expect(pane.get_by_role('heading',name='Fixture NAS',exact=True)).to_be_visible(timeout=15000)
                        if prefix.startswith('before-'):
                            expect(page.get_by_test_id('module-ui-fallback')).to_be_visible(timeout=15000)
                        else:
                            expect(page.get_by_test_id('module-ui-loaded')).to_be_visible(timeout=15000)
                            expect(page.get_by_test_id('module-ui-fallback')).to_have_count(0)
                        details=pane.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True)
                        if details.count(): details.first.click()
                        nav=pane.locator('nav.rf-workspace-tabs')
                        labels=[('overview','Обзор','Overview'),('network','Сеть','Network'),('connections','Подключения','Connections'),('checks','Проверки','Checks'),('migration','Миграция','Migration'),('terminal','Терминал','Terminal'),('files','Файлы','Files'),('proxy','Reverse Proxy','Reverse Proxy'),('software','Приложения','Software'),('backup','Резервное копирование','Backup Center')]
                        for section,ru_label,en_label in labels:
                            button=nav.get_by_role('button',name=ru_label if locale=='ru' else en_label,exact=True)
                            if button.count():
                                try: button.first.click(timeout=5000)
                                except Exception: pass
                            page.screenshot(path=str(work/f'{prefix}{section}-{locale}.png'),full_page=True)
                            if section=='overview':
                                mode=pane.get_by_test_id('server-list-mode')
                                if mode.count():
                                    mode.get_by_role('button',name='Таблица' if locale=='ru' else 'Table',exact=True).click()
                                    page.screenshot(path=str(work/f'{prefix}servers-table-{locale}.png'),full_page=True)
                                    mode.get_by_role('button',name='Карточки' if locale=='ru' else 'Cards',exact=True).click()

                    try:
                        if module_build is not None:
                            module_enabled=False
                            capture_sections('before-')
                            module_enabled=True
                            capture_sections('after-')
                        page.goto(origin+'/integrations',wait_until='domcontentloaded');server_card=page.locator('.integration-card').filter(has=page.get_by_role('heading',name='Серверы' if locale=='ru' else 'Servers',exact=True));expect(server_card).to_be_visible(timeout=15000);server_card.locator('a[href="/server-hub"]').click();pane=page.locator('.rf-server-hub-page');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                        expect(pane.get_by_text('Доступность не проверялась' if locale=='ru' else 'Availability not checked',exact=True)).to_be_visible();expect(page.locator('.global-tree-row a[href="/server-hub"]')).to_be_visible()
                        # Wide: all tabs fit, no duplicate menu or clipped links.
                        menu=page.locator('.header-menu');summary=menu.locator('summary');panel=menu.locator('.header-menu-panel');nav=page.locator('.header-navigation .main-nav')
                        def check_wide(width):
                            page.set_viewport_size({'width':width,'height':900})
                            expect(nav).to_be_visible();expect(summary).not_to_be_visible()
                            expect(nav.locator('a[href="/integrations"].active')).to_be_visible()
                            expect(nav.locator('a[href="/apps"]')).to_have_text('Приложения' if locale=='ru' else 'Apps')
                            expect(nav.locator('a[href="/policy-objects"]')).to_have_text('Политики' if locale=='ru' else 'Policies')
                            assert nav.evaluate('(n)=>{const box=n.parentElement.getBoundingClientRect();return [...n.querySelectorAll("a")].every(a=>{const r=a.getBoundingClientRect();return r.left>=box.left-1 && r.right<=box.right+1;});}'), 'wide tabs clipped'
                            assert not menu.evaluate('(x)=>x.open'), 'hidden menu still open'
                        for width in (2560,2048):check_wide(width)
                        # Narrow: one compact menu with all routes and normal dismissal.
                        for width in (390,):
                            page.set_viewport_size({'width':width,'height':844})
                            expect(summary).to_be_visible();expect(nav).not_to_be_visible();summary.click()
                            expect(panel.locator('a[href="/integrations"].active')).to_be_visible()
                            expect(panel.locator('a[href="/apps"]')).to_be_visible();expect(panel.locator('a[href="/settings"]')).to_be_visible()
                            assert panel.evaluate('(x)=>{const r=x.getBoundingClientRect();return r.left>=0 && r.right<=innerWidth+1 && r.bottom<=innerHeight+1}'), 'header menu outside viewport'
                            page.keyboard.press('Escape');expect(panel).not_to_be_visible()
                            assert not menu.evaluate('(x)=>x.open'), 'Escape did not close details'
                            expect(summary).to_be_focused();summary.click();expect(panel).to_be_visible()
                            page.mouse.click(1,1);expect(panel).not_to_be_visible()
                            assert not menu.evaluate('(x)=>x.open'), 'Outside click did not close details'
                            summary.click();expect(panel).to_be_visible()
                        check_wide(2048)
                        page.set_viewport_size({'width':390,'height':844});expect(summary).to_be_visible();expect(panel).not_to_be_visible()
                        assert not menu.evaluate('(x)=>x.open'), 'menu reopened after resizing'
                        # LS-02/03: same compiled header; exercise UI and real API contract via fixture.
                        bell=page.locator('.live-trigger');expect(bell.locator('.live-count')).to_have_text('2')
                        bell.click();live=page.locator('.live-panel');expect(live).to_be_visible()
                        assert live.evaluate('(x)=>{const r=x.getBoundingClientRect();return r.left>=0 && r.right<=innerWidth+1 && r.bottom<=innerHeight+1}'), 'Live Service outside viewport'
                        active=live.locator('.live-active');expect(active.locator('article')).to_have_count(2)
                        active.get_by_role('button',name='Прочитано' if locale=='ru' else 'Mark read',exact=True).click()
                        expect(active.locator('article')).to_have_count(1);expect(bell.locator('.live-count')).to_have_text('1')
                        read=live.locator('.live-read');expect(read.locator('summary')).to_be_visible();expect(read.locator('article')).not_to_be_visible()
                        read.locator('summary').click();expect(read.locator('article')).to_be_visible();read.locator('summary').click()
                        active.get_by_role('button',name='Установить исправление' if locale=='ru' else 'Install hotfix',exact=True).click()
                        expect(active.locator('article')).to_have_count(0);expect(bell.locator('.live-count')).to_have_count(0)
                        expect(live.get_by_text('Всё актуально' if locale=='ru' else 'All caught up',exact=True)).to_be_visible()
                        installed=live.locator('.live-installed');expect(installed.locator('summary')).to_be_visible();expect(installed.locator('article')).not_to_be_visible()
                        installed.locator('summary').click();installed.get_by_role('button',name='Отменить исправление' if locale=='ru' else 'Roll back',exact=True).click()
                        expect(installed).to_have_count(0);expect(active.locator('article')).to_have_count(1);expect(bell.locator('.live-count')).to_have_text('1')
                        history=live.locator('.live-history');history.locator('summary').click()
                        labels={'applied':('Установлено','Installed'),'rolled_back':('Отменено пользователем','Rolled back by user'),'integrated':('Включено в обновление','Integrated into update'),'withdrawn':('Отозвано разработчиком','Withdrawn by developer'),'superseded':('Заменено новой редакцией','Superseded by a new revision'),'incompatible':('Несовместимо с текущей версией','Incompatible with current version'),'retired':('Действие завершено','No longer active')}
                        for action,translations in labels.items():
                            event=history.locator(f'[data-action="{action}"]');expect(event.get_by_text(translations[0 if locale=='ru' else 1],exact=True)).to_be_visible()
                        legacy=history.locator('[data-action="retired"]');expect(legacy.get_by_text('Включено в текущую версию' if locale=='ru' else 'Integrated into current version',exact=True)).to_be_visible()
                        expect(legacy.get_by_text('Причина завершения ранее не записывалась.' if locale=='ru' else 'The earlier retirement reason was not recorded.',exact=True)).to_be_visible()
                        history.locator('summary').click()
                        print('LS04_BROWSER: PASS / '+locale+' / retirement reasons and legacy history',flush=True)
                        page.keyboard.press('Escape');expect(live).not_to_be_visible()
                        model['live_items']=[]
                        print('LS03_BROWSER: PASS / '+locale+' / dismiss / install / rollback / compact panel',flush=True)
                        page.set_viewport_size({'width':1280,'height':900})
                        expect(pane.get_by_text('HTTP(S)',exact=True)).to_be_visible();pane.locator('input').fill('not-found');expect(pane.get_by_text('Ничего не найдено' if locale=='ru' else 'No matching devices',exact=True)).to_be_visible();pane.locator('input').fill('storage');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible();pane.locator('input').fill('')
                        refresh=pane.get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True)
                        for mode,ru,en in [('empty','Каталог пуст. Добавьте первый сервер.','Catalogue empty. Add your first server.'),('error','Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'),('bad-schema','Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'),('unavailable','Server Module не отвечает или не установлен.','Server Module is unavailable or not installed.')]:
                            model['mode']=mode;refresh.click();expect(pane.get_by_text(ru if locale=='ru' else en,exact=True)).to_be_visible(timeout=15000);expect(refresh).to_be_enabled();expect(pane.get_by_role('heading',name='Fixture NAS')).to_have_count(0)
                        model['mode']='ready';refresh.click();expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                        assert len(model['mutations'])==start_mutations,model['mutations']
                        expect(pane.locator('.rf-module-header')).to_have_count(0)
                        module_root=page.get_by_test_id('module-ui-loaded')
                        expect(module_root).to_be_visible()
                        assert module_root.evaluate("x=>{const s=getComputedStyle(x),p=x.parentElement;return s.maxWidth==='none'&&p&&x.clientWidth>=p.clientWidth-2;}"), 'H4C module root must fill Core content without a local max-width'
                        view_mode=pane.get_by_test_id('server-list-mode');expect(view_mode).to_be_visible()
                        view_mode.get_by_role('button',name='Таблица' if locale=='ru' else 'Table',exact=True).click();expect(pane.get_by_test_id('server-table-view')).to_be_visible();expect(pane.get_by_test_id('server-card-view')).to_have_count(0)
                        page.reload(wait_until='domcontentloaded');expect(pane.get_by_test_id('server-table-view')).to_be_visible()
                        pane.get_by_test_id('server-list-mode').get_by_role('button',name='Карточки' if locale=='ru' else 'Cards',exact=True).click();expect(pane.get_by_test_id('server-card-view')).to_be_visible()
                        def click(ru,en):pane.get_by_role('button',name=ru if locale=='ru' else en,exact=True).click()
                        expect(pane.get_by_role('button',name='Включить опрос' if locale=='ru' else 'Enable polling')).to_have_count(0)
                        click('Настройки','Settings')
                        click('Включить опрос','Enable polling');expect(pane.get_by_text('Доступен · 14 ms · HTTP 200' if locale=='ru' else 'Reachable · 14 ms · HTTP 200',exact=True)).to_be_visible(timeout=15000)
                        click('Выключить опрос','Disable polling');expect(pane.get_by_text('Доступность не проверялась' if locale=='ru' else 'Availability not checked',exact=True)).to_be_visible(timeout=15000)
                        click('Выключить автозапуск','Disable autostart');expect(pane.get_by_role('button',name='Включить автозапуск' if locale=='ru' else 'Enable autostart')).to_be_visible(timeout=15000)
                        click('Остановить','Stop');expect(pane.get_by_text('Модуль остановлен' if locale=='ru' else 'Module stopped',exact=True)).to_be_visible(timeout=15000)
                        click('Запустить','Start');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000);assert not model['autostart']
                        click('Добавить сервер','Add server');pane.get_by_role('checkbox',name='Добавить подключение сразу' if locale=='ru' else 'Add connection now').uncheck();pane.get_by_label('Название' if locale=='ru' else 'Name',exact=True).fill('Fixture VPS');click('Проверить и сохранить','Preview and save');expect(pane.get_by_role('heading',name='Fixture VPS')).to_be_visible(timeout=15000)
                        vps=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture VPS',exact=True));expect(vps).to_have_count(1);vps.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click();click('Подключения','Connections');vps.get_by_role('button',name='Добавить подключение' if locale=='ru' else 'Add connection',exact=True).click();pane.get_by_label('Адрес или домен' if locale=='ru' else 'Address or hostname',exact=True).fill('fixture.invalid');expect(pane.get_by_role('checkbox',name='Разрешить автоматические проверки доступности' if locale=='ru' else 'Allow automatic availability checks')).not_to_be_checked();click('Проверить и сохранить','Preview and save');expect(vps.get_by_text('HTTP(S)',exact=True)).to_be_visible(timeout=15000);assert model['foundation']['checkPolicies'][-1]['enabled'] is False
                        vps.get_by_role('button',name='Удалить' if locale=='ru' else 'Delete',exact=True).click();click('Проверить и сохранить','Preview and save');expect(vps).to_have_count(0,timeout=15000)
                        assert model['mutations'][start_mutations:]==['monitoring-on','monitoring-off','autostart-off','stop','start','preview','save','preview','save','preview','save'],model['mutations']
                        model['foundation']['connections'][0]['adapterId']='rfs-api';model['polling']=True;model['generation']+=1;refresh.click();expect(pane.get_by_text('RFS API',exact=True)).to_be_visible(timeout=15000);expect(pane.get_by_text('12.5%',exact=True)).to_be_visible(timeout=15000);expect(pane.get_by_text('25.0%',exact=True)).to_be_visible();expect(pane.get_by_text('50.0%',exact=True)).to_be_visible()
                        nas=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture NAS',exact=True))
                        expect(nas.locator('.rf-gauge-fill')).to_have_count(3)
                        assert 0 < nas.bounding_box()['width'] <= 442, nas.bounding_box()
                        assert nas.locator('.rf-gauge-fill').first.evaluate("x=>parseFloat(x.getAttribute('stroke-dasharray'))>0 && getComputedStyle(x).stroke!=='none'")
                        assert pane.locator('.rf-service').bounding_box()['height'] < 90
                        page.screenshot(path=str(work/f'dashboard-cards-{locale}.png'),full_page=True)
                        pane.get_by_test_id('server-list-mode').get_by_role('button',name='Таблица' if locale=='ru' else 'Table',exact=True).click()
                        expect(pane.get_by_test_id('server-table-view')).to_be_visible()
                        page.screenshot(path=str(work/f'h4e-servers-table-{locale}.png'),full_page=True)
                        pane.get_by_test_id('server-list-mode').get_by_role('button',name='Карточки' if locale=='ru' else 'Cards',exact=True).click()
                        expect(pane.get_by_test_id('server-card-view')).to_be_visible()
                        nas.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click()
                        expect(nas).to_have_class(re.compile(r'\brf-device-detail\b'))
                        expect(pane.locator('.rf-overview')).to_have_count(0)
                        expect(nas.get_by_role('heading',name=('История нагрузки' if locale=='ru' else 'Resource history')+' (3/4)',exact=True)).to_be_visible()
                        expect(nas.locator('.rf-chart')).to_have_count(5)
                        expect(nas.locator('.rf-chart').first.locator('.chart-line')).to_have_count(2)
                        expect(nas.locator('.rf-chart').first.locator('.chart-area')).to_have_count(1)
                        expect(nas.locator('.rf-chart').last.locator('.chart-series')).to_have_count(2)
                        period=nas.get_by_label('Период' if locale=='ru' else 'Period',exact=True)
                        period.select_option('2');expect(period).to_have_value('2');expect(nas.locator('.rf-chart').first.locator('.chart-hit')).to_have_count(2);period.select_option('0');expect(nas.locator('.rf-chart').first.locator('.chart-hit')).to_have_count(3)
                        expect(nas.locator('.rf-chart').last.get_by_text('1.0 '+('МиБ' if locale=='ru' else 'MiB'),exact=True)).to_be_visible()
                        overview_toggle=nas.get_by_test_id('overview-mode-toggle');expect(overview_toggle.get_by_role('button',name='Компактно' if locale=='ru' else 'Compact',exact=True)).to_have_class(re.compile(r'\bactive\b'))
                        overview_toggle.get_by_role('button',name='Подробно' if locale=='ru' else 'Detailed',exact=True).click();expect(nas.get_by_test_id('server-resource-charts')).to_have_class(re.compile(r'\brf-charts-detailed\b'))
                        page.reload(wait_until='domcontentloaded');expect(nas.get_by_test_id('server-resource-charts')).to_have_class(re.compile(r'\brf-charts-detailed\b') )
                        nas.get_by_test_id('overview-mode-toggle').get_by_role('button',name='Компактно' if locale=='ru' else 'Compact',exact=True).click()
                        page.set_viewport_size({'width':390,'height':844});expect(nas.locator('.rf-chart').first).to_be_visible();assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in resource charts'
                        page.set_viewport_size({'width':1280,'height':900})
                        print('W4R_CHARTS: PASS / '+locale,flush=True)
                        # W4.G shared renderer: preserve the approved server visual/data contract.
                        assert nas.locator('.rf-chart .chart-area').first.evaluate("e=>getComputedStyle(e).fill.includes('rf-area-')")
                        assert nas.locator('.rf-chart .chart-line').first.evaluate("e=>getComputedStyle(e).stroke!=='none'")
                        assert nas.evaluate("e=>{const ids=[...e.querySelectorAll('linearGradient[id^=rf-area-]')].map(x=>x.id);return ids.length===new Set(ids).size;}")
                        # Shared SVG axis contract: five percentage ticks and two time labels.
                        cpu_axis=nas.locator('.rf-chart').first.locator('svg text.axis-label')
                        expect(cpu_axis).to_have_count(7)
                        labels=cpu_axis.all_text_contents()
                        ticks=[float(v.removesuffix('%')) for v in labels[:5]]
                        assert all(v.endswith('%') for v in labels[:5]) and ticks[-1]==0 and all(a>b for a,b in zip(ticks,ticks[1:])), 'W4G_SERVER_AXIS_TICKS'
                        assert all(re.fullmatch(r'\d{2}:\d{2}:\d{2}',v) for v in labels[5:]), 'W4G_SERVER_TIME_LABELS'
                        print('W4G_SVG_AXIS: PASS / SERVER / '+locale,flush=True)
                        print('W4G_SHARED_SERVER_CHARTS: PASS / '+locale,flush=True)
                        expect(nas.locator('.rf-chart').first.locator('.chart-hit')).to_have_count(3)
                        expect(nas.get_by_label('Основной интерфейс' if locale=='ru' else 'Primary interface',exact=True)).to_have_value('eth0')
                        page.screenshot(path=str(work/f'dashboard-{locale}.png'),full_page=True)
                        click('Сеть','Network');expect(nas.get_by_text('eth0',exact=True)).to_be_visible();expect(nas.locator('.rf-chart')).to_have_count(0)
                        click('Проверки','Checks');expect(nas.locator('.rf-network-row')).to_have_count(4)
                        click('Подключения','Connections');expect(nas.get_by_role('button',name='Настроить токен' if locale=='ru' else 'Configure token',exact=True)).to_be_visible()
                        print('W44D2_LAYOUT: PASS / '+locale,flush=True)
                        click('Настроить токен','Configure token');expect(pane.get_by_role('heading',name='Токен доступа RFS' if locale=='ru' else 'RFS access token',exact=True)).to_be_visible();dlg=pane.locator('dialog.rf-settings-dialog[open]');expect(dlg).to_have_count(1);assert dlg.evaluate('(x)=>x.matches(\":modal\")');assert dlg.evaluate('(x)=>{const r=x.getBoundingClientRect();return r.top>=0&&r.left>=0&&r.bottom<=innerHeight+1&&r.right<=innerWidth+1;}');expect(pane.locator('input[type=password]')).to_have_count(0);expect(pane.get_by_text('/opt/bin/routerforge-server-manager --rfs-bind fixture-http',exact=True)).to_be_visible();page.keyboard.press('Escape');expect(dlg).to_have_count(0);page.set_viewport_size({'width':390,'height':844});click('Настроить токен','Configure token');expect(dlg).to_have_count(1);assert dlg.evaluate('(x)=>{const r=x.getBoundingClientRect();return r.top>=0&&r.left>=0&&r.bottom<=innerHeight+1&&r.right<=innerWidth+1;}');click('Закрыть','Close');expect(dlg).to_have_count(0);page.set_viewport_size({'width':1280,'height':900})
                        assert len(model['mutations'])==start_mutations+11,model['mutations']
                        click('← Все серверы','← All servers');expect(pane.locator('.rf-overview')).to_be_visible()
                        model['foundation']['connections'][0]['adapterId']='http';model['polling']=False;model['generation']+=1;refresh.click();expect(pane.get_by_text('HTTP(S)',exact=True)).to_be_visible(timeout=15000)
                        click('Добавить сервер','Add server')
                        field=pane.get_by_label('Название' if locale=='ru' else 'Name',exact=True);expect(field).to_be_visible()
                        port=pane.get_by_label('Порт' if locale=='ru' else 'Port',exact=True);host=pane.get_by_label('Адрес или домен' if locale=='ru' else 'Address or hostname',exact=True)
                        assert field.evaluate('(e)=>getComputedStyle(e).borderTopStyle')=='solid'
                        assert field.evaluate('(e)=>getComputedStyle(e).appearance')=='none'
                        assert port.bounding_box()['width'] < host.bounding_box()['width']
                        switch=pane.get_by_role('checkbox',name='Разрешить автоматические проверки доступности' if locale=='ru' else 'Allow automatic availability checks');expect(switch).not_to_be_checked();switch.focus();switch.press('Space');expect(switch).to_be_checked();switch.press('Space');expect(switch).not_to_be_checked()
                        assert switch.evaluate('(e)=>getComputedStyle(e).appearance')=='none'
                        page.screenshot(path=str(work/f'forms-{locale}.png'),full_page=True)
                        page.set_viewport_size({'width':390,'height':844});assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in wizard';page.set_viewport_size({'width':1280,'height':900})
                        print('W44D3_FORMS: PASS / '+locale,flush=True)
                        pane.get_by_label('Название' if locale=='ru' else 'Name',exact=True).fill('Wizard RFS');pane.get_by_label('Адрес или домен' if locale=='ru' else 'Address or hostname',exact=True).fill('rfs.example.org');expect(pane.get_by_label('Порт' if locale=='ru' else 'Port',exact=True)).to_have_value('2233');expect(pane.get_by_label('Тип сервиса' if locale=='ru' else 'Service type',exact=True)).to_have_value('rfs-api');click('Проверить и сохранить','Preview and save');expect(pane.get_by_role('heading',name='Токен доступа RFS' if locale=='ru' else 'RFS access token',exact=True)).to_be_visible(timeout=15000);expect(pane.locator('input[type=password]')).to_have_count(0);assert model['foundation']['connections'][-1]['endpoints'][0]['port']==2233;assert model['foundation']['checkPolicies'][-1]['enabled'] is False
                        # Verify the exact persisted wizard contract, not just the visible defaults.
                        saved=model['foundation']; device=next(d for d in saved['devices'] if d['name']=='Wizard RFS'); conn=saved['connections'][-1]; policy=saved['checkPolicies'][-1]
                        assert conn['deviceId']==device['id'] and conn['adapterId']=='rfs-api' and conn['protocol']=='https' and conn['purpose']=='monitor' and conn['transport']=='direct' and conn['enabled'] is True,conn
                        assert conn['credentialRef'] is None and 'token' not in conn and len(conn['endpoints'])==1,conn
                        endpoint=conn['endpoints'][0];assert endpoint['host']=='rfs.example.org' and endpoint['scheme']=='https' and endpoint['port']==2233 and endpoint['scope']=='external' and endpoint['trustProfileRef'] is None,endpoint
                        assert policy['connectionId']==conn['id'] and policy['intervalSec']==30 and policy['enabled'] is False,policy
                        expect(pane.get_by_text('/opt/bin/routerforge-server-manager --rfs-bind '+conn['id'],exact=True)).to_be_visible()
                        assert model['mutations'][start_mutations+11:]==['preview','save'],model['mutations']
                        print('W44D_WIZARD_PERSISTED_CONTRACT: PASS / '+locale,flush=True)
                        click('Закрыть','Close');wizard=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Wizard RFS',exact=True));wizard.get_by_role('button',name='Удалить' if locale=='ru' else 'Delete',exact=True).click();click('Проверить и сохранить','Preview and save');expect(wizard).to_have_count(0,timeout=15000);assert model['mutations'][start_mutations+11:]==['preview','save','preview','save'],model['mutations']
                        page.set_viewport_size({'width':390,'height':844});expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible();assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in Server Module'
                        nas=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture NAS',exact=True));nas.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click();click('Подключения','Connections');assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in detail view';click('← Все серверы','← All servers')
                        # W4.5B: the real compiled editor creates an SSH terminal profile without a polling policy.
                        page.set_viewport_size({'width':1280,'height':900})
                        nas=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture NAS',exact=True));nas.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click();click('Подключения','Connections')
                        nas.get_by_role('button',name='Добавить подключение' if locale=='ru' else 'Add connection',exact=True).click()
                        protocol=pane.get_by_role('combobox',name='Протокол' if locale=='ru' else 'Protocol',exact=True)
                        expect(protocol).to_have_count(1)
                        expect(protocol).to_be_visible()
                        expect(protocol.locator('option[value=ssh]')).to_have_count(1)
                        protocol.select_option('ssh')
                        expect(protocol).to_have_value('ssh')
                        expect(pane.get_by_label('Порт' if locale=='ru' else 'Port',exact=True)).to_have_value('22')
                        expect(pane.get_by_role('checkbox',name='Разрешить автоматические проверки доступности' if locale=='ru' else 'Allow automatic availability checks')).to_have_count(0)
                        pane.get_by_label('Адрес или домен' if locale=='ru' else 'Address or hostname',exact=True).fill('ssh.example.org')
                        pane.get_by_label('Порт' if locale=='ru' else 'Port',exact=True).fill('2202');click('Проверить и сохранить','Preview and save')
                        row=nas.locator('.rf-connection').filter(has=page.get_by_text('SSH',exact=True));expect(row).to_have_count(1,timeout=15000)
                        sshc=next(c for c in model['foundation']['connections'] if c['protocol']=='ssh');assert sshc['adapterId']=='ssh-linux' and sshc['purpose']=='terminal' and sshc['transport']=='direct' and sshc['credentialRef'] is None,sshc
                        assert sshc['endpoints'][0]['scheme']=='ssh' and sshc['endpoints'][0]['port']==2202 and sshc['endpoints'][0]['host']=='ssh.example.org',sshc
                        assert not any(p['connectionId']==sshc['id'] for p in model['foundation']['checkPolicies'])
                        row.get_by_role('button',name='Доверие SSH' if locale=='ru' else 'SSH host trust',exact=True).click()
                        expect(row.get_by_text('/opt/bin/routerforge-server-manager --ssh-host-trust '+sshc['id']+' --ssh-host-action probe',exact=True)).to_be_visible()
                        assert '/api/modules/server-manager/ssh-host-trust' not in model['calls'][start_calls:],model['calls'][start_calls:]
                        row.get_by_role('button',name='Учётные данные SSH' if locale=='ru' else 'SSH credentials',exact=True).click()
                        expect(row.get_by_text('Ввод учётных данных SSH доступен по внутреннему IP или через HTTPS с авторизацией root.' if locale=='ru' else 'SSH credential entry is available on the private IP or over HTTPS with root authentication.',exact=True)).to_be_visible()
                        expect(row.locator('.ssh-credential input,.ssh-credential textarea')).to_have_count(0)
                        assert '/api/modules/server-manager/ssh-credential' not in model['calls'][start_calls:],model['calls'][start_calls:]
                        print('W45C_SSH_CREDENTIAL_HTTP_GUARD: PASS / '+locale,flush=True)
                        page.set_viewport_size({'width':390,'height':844});assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in SSH trust';page.set_viewport_size({'width':1280,'height':900})
                        row.get_by_role('button',name='Удалить подключение' if locale=='ru' else 'Delete connection',exact=True).click();click('Проверить и сохранить','Preview and save');expect(row).to_have_count(0,timeout=15000);click('← Все серверы','← All servers')
                        print('W45B_SSH_PROFILE_HTTP_GUARD: PASS / '+locale,flush=True)
                        page.set_viewport_size({'width':1280,'height':900});page.goto(origin+'/apps?tab=routerforge',wait_until='domcontentloaded');card=page.locator('.catalog-card').filter(has=page.get_by_role('heading',name='Серверы' if locale=='ru' else 'Servers',exact=True));expect(card).to_be_visible(timeout=15000);expect(card.locator('a[href="/server-hub"]')).to_be_visible();expect(page.locator('.rf-server-preview-card')).to_have_count(0)
                        model['installed']=False;page.reload(wait_until='domcontentloaded');expect(page.locator('.rf-server-preview-card')).to_be_visible(timeout=15000);expect(card).to_have_count(0)
                        model['available']=True;page.reload(wait_until='domcontentloaded');expect(card).to_be_visible(timeout=15000);expect(page.locator('.rf-server-preview-card')).to_have_count(0)
                        assert not errors,errors
                        assert not transport_errors,transport_errors
                        assert 'index.html' in served and any(x.endswith('.js') for x in served),served
                        page.screenshot(path=str(work/f'{locale}.png'),full_page=True)
                        # Keep a real history across a full reload of the compiled Home route.
                        model.update(home=True,home_uptime=3600)
                        try:
                            key='routerforge:workspace:history:v1'
                            seeded=page.evaluate('''key=>{const now=Date.now(),times=[now-30000,now-15000];sessionStorage.setItem(key,JSON.stringify({version:1,bootAt:now-3600000,history:{cpu:[{time:times[0],value:13},{time:times[1],value:25}]},keys:{}}));return times;}''',key)
                            retained='''([key,times])=>{const cache=JSON.parse(sessionStorage.getItem(key)||'null'),rows=cache?.history?.cpu||[];return times.every(t=>rows.some(p=>p.time===t))&&rows.some(p=>p.value===41);}'''
                            page.goto(origin+'/',wait_until='domcontentloaded')
                            cpu_chart=page.locator('.rf-ws-tile[data-widget="cpu"] .rf-ws-chart')
                            expect(cpu_chart).to_be_visible(timeout=12000)
                            page.wait_for_function(retained,arg=[key,seeded],timeout=12000)
                            page.reload(wait_until='domcontentloaded')
                            expect(cpu_chart).to_be_visible(timeout=12000)
                            page.wait_for_function(retained,arg=[key,seeded],timeout=12000)
                            # A new router boot must not display the old series.
                            model['home_uptime']=5
                            page.reload(wait_until='domcontentloaded')
                            page.wait_for_function('''([key,times])=>{const cache=JSON.parse(sessionStorage.getItem(key)||'null'),rows=cache?.history?.cpu||[];return rows.some(p=>p.value===41)&&times.every(t=>!rows.some(p=>p.time===t))&&Date.now()-cache.bootAt<60000;}''',arg=[key,seeded],timeout=12000)
                            assert not errors,errors
                            assert not transport_errors,transport_errors
                            print('W4H_HOME_RELOAD: PASS / '+locale,flush=True)
                        finally:
                            model['home']=False
                        for transport in ('https','lan'):
                            # Intercepted HTTPS root session or routed LAN without a login.
                            origin=BASE_URL if transport=='https' else 'http://192.168.10.1:2233'
                            model.update(secure=True,local_http=(transport=='lan'),trust_state='trusted',mode='ready',installed=True,available=False,running=True,autostart=True,polling=False,foundation=copy.deepcopy(initial),generation=7,credential_actions=[],profile_revision='',ssh_fixture_id=sshc['id'])
                            model['foundation']['connections'].append(copy.deepcopy(sshc))
                            if transport=='lan':model['foundation']['connections'][0]['adapterId']='rfs-api'
                            try:
                                page.goto(origin+'/server-hub',wait_until='domcontentloaded');pane=page.locator('.rf-server-hub-page');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                                nas=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture NAS',exact=True));nas.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click();click('Подключения','Connections')
                                row=nas.locator('.rf-connection').filter(has=page.get_by_text('SSH',exact=True));expect(row).to_have_count(1)
                                row.get_by_role('button',name='Учётные данные SSH' if locale=='ru' else 'SSH credentials',exact=True).click()
                                profile=row.locator('.ssh-credential');user=profile.get_by_label('Имя пользователя' if locale=='ru' else 'Username',exact=True);expect(user).to_be_visible(timeout=15000)
                                auth_status=page.evaluate("async()=>await (await fetch('/api/auth/status')).json()")
                                assert auth_status['authenticated'] is True
                                assert auth_status['required'] is (transport=='https')
                                assert auth_status['user']==('root' if transport=='https' else ''),auth_status
                                user.fill('fixture-user');profile.get_by_label('Пароль SSH' if locale=='ru' else 'SSH password',exact=True).fill('fixture-password')
                                profile.get_by_role('button',name='Сохранить профиль' if locale=='ru' else 'Save profile',exact=True).click()
                                expect(profile.get_by_text('Профиль сохранён' if locale=='ru' else 'Profile stored',exact=True)).to_be_visible(timeout=15000)
                                expect(user).to_have_count(0)
                                row.get_by_role('button',name='Проверить подключение' if locale=='ru' else 'Check connection',exact=True).click()
                                expect(row.locator('.rf-check-summary').get_by_text('● Авторизация: Вход успешен' if locale=='ru' else '● Authentication: Login successful',exact=True)).to_be_visible(timeout=15000)
                                all_button=pane.get_by_role('button',name='Проверить все подключения' if locale=='ru' else 'Check all connections',exact=True);before_checks=model['calls'].count('/api/modules/server-manager/manual-check');all_button.click();expect(nas.locator('.rf-check-summary').filter(has_text='Вручную' if locale=='ru' else 'Manual')).to_have_count(2,timeout=20000);expect(all_button).to_be_enabled(timeout=20000);assert model['calls'].count('/api/modules/server-manager/manual-check')==before_checks+2
                                model['terminal_calls']=[];model['terminal_input']=bytearray()
                                nas.get_by_role('button',name='Открыть терминал' if locale=='ru' else 'Open terminal',exact=True).click()
                                panel=nas.locator('.rf-remote-terminal');expect(panel.locator('.terminal-head [role=status]')).to_have_text('● Подключено' if locale=='ru' else '● Connected',timeout=20000)
                                # The connection diagnostics are now a separate tab; keep the terminal session alive.
                                expect(row).to_have_count(0)
                                click('Подключения','Connections');expect(panel).to_be_hidden()
                                expect(row.locator('.rf-check-summary').get_by_text('● Сессия: подключено' if locale=='ru' else '● Session: connected',exact=True)).to_be_visible()
                                click('Открыть терминал','Open terminal');expect(panel).to_be_visible();expect(panel.locator('.terminal-head [role=status]')).to_have_text('● Подключено' if locale=='ru' else '● Connected');assert len(model['terminal_calls'])==1
                                panel.locator('.xterm-helper-textarea').focus();page.keyboard.type('pwd');page.keyboard.press('Enter')
                                for _ in range(20):
                                    if b'pwd\r' in model['terminal_input']:break
                                    page.wait_for_timeout(50)
                                panel.get_by_role('button',name='Отключиться' if locale=='ru' else 'Disconnect',exact=True).click()
                                expect(panel.locator('.terminal-head [role=status]')).to_have_text('● Не подключено' if locale=='ru' else '● Disconnected')
                                assert len(model['terminal_calls'])==1 and b'pwd\r' in model['terminal_input'],model['terminal_calls']
                                panel.get_by_role('button',name='Закрыть терминал' if locale=='ru' else 'Close terminal',exact=True).click();expect(panel).to_have_count(0)
                                click('Подключения','Connections')
                                expect(row.locator('.rf-check-summary').get_by_text('● Сессия: не подключено' if locale=='ru' else '● Session: not connected',exact=True)).to_be_visible()
                                print('W45E_REMOTE_TERMINAL_FIXTURE: PASS / '+locale+' / '+transport,flush=True)
                                model['sftp_calls']=[];model['sftp_ops']=[];model['sftp_requests']=[];model['sftp_fs']={'/root':{'fixture.txt':b'fixture','folder':None},'/root/folder':{}};sftp_calls_start=len(model['calls'])
                                page.evaluate("id=>localStorage.removeItem('rf.sftp.ui.v1.'+id)",sshc['id'])
                                nas.get_by_role('button',name='Открыть файлы' if locale=='ru' else 'Open files',exact=True).click()
                                files=nas.locator('.rf-remote-files');entry=files.get_by_role('button').filter(has_text='fixture.txt');expect(entry).to_have_count(1,timeout=20000);entry.click()
                                click('Подключения','Connections');expect(files).to_be_hidden()
                                expect(row.locator('.rf-check-summary').get_by_text('● Авторизация: Вход успешен' if locale=='ru' else '● Authentication: Login successful',exact=True)).to_be_visible()
                                click('Открыть файлы','Open files');expect(files).to_be_visible();assert len(model['sftp_calls'])==1
                                files.get_by_role('button',name='Редактировать текст' if locale=='ru' else 'Edit text',exact=True).click()
                                expect(files.get_by_label('Содержимое файла' if locale=='ru' else 'File contents',exact=True)).to_have_value('fixture',timeout=15000)
                                files.locator('.editor-sheet .close').click();expect(files.locator('.editor-sheet')).to_have_count(0)
                                assert len(model['sftp_calls'])==1 and model['sftp_ops']==['list','read'],model['sftp_ops']
                                # W4.8-S: edit emits a verified backup path and revision.
                                files.get_by_role('button').filter(has_text='fixture.txt').click();files.get_by_role('button',name='Редактировать текст' if locale=='ru' else 'Edit text',exact=True).click()
                                editor=files.get_by_label('Содержимое файла' if locale=='ru' else 'File contents',exact=True);expect(editor).to_have_value('fixture',timeout=15000)
                                editor.fill('fixture edited');editor.press('Control+s');expect(files.locator('.editor-sheet')).to_have_count(0,timeout=15000)
                                expect(files.get_by_text('/root/.routerforge-backup-'+'a'*32,exact=False)).to_be_visible(timeout=15000)
                                assert model['sftp_fs']['/root']['.routerforge-backup-'+'a'*32]==b'fixture' and model['sftp_fs']['/root']['fixture.txt']==b'fixture edited'
                                print('W48S_SFTP_BACKUP_UI: PASS / '+locale+' / '+transport,flush=True)
                                # Commander: one SFTP connection, independent paths.
                                files.get_by_role('button',name='◫ Commander',exact=True).click();expect(files.locator('.file-pane')).to_have_count(2)
                                left=files.locator('.file-pane').nth(0);right=files.locator('.file-pane').nth(1)
                                path_input=right.get_by_label('Путь 2' if locale=='ru' else 'Path 2',exact=True)
                                expect(path_input).to_have_value('/root',timeout=15000)
                                path_input.fill('/root/folder');right.get_by_role('button',name='Перейти' if locale=='ru' else 'Go',exact=True).click();expect(right.locator('.pane-status')).to_contain_text('/root/folder')
                                expect(left.get_by_role('button').filter(has_text='fixture.txt')).to_be_enabled(timeout=15000)
                                # Native HTML5 drag events with DataTransfer, same-component token.
                                source=left.get_by_role('button').filter(has_text='fixture.txt');target=right.locator('.drop-zone')
                                dt=page.evaluate_handle('new DataTransfer()')
                                source.dispatch_event('dragstart',{'dataTransfer':dt});target.dispatch_event('dragover',{'dataTransfer':dt});target.dispatch_event('drop',{'dataTransfer':dt});source.dispatch_event('dragend',{'dataTransfer':dt});dt.dispose()
                                expect(right.get_by_role('button').filter(has_text='fixture.txt')).to_be_visible(timeout=15000)
                                assert any(a['op']=='copy' and a['path']=='/root/fixture.txt' and a['dest']=='/root/folder/fixture.txt' for a in model['sftp_requests']),model['sftp_requests']
                                assert model['sftp_fs']['/root']['fixture.txt']==model['sftp_fs']['/root/folder']['fixture.txt']==b'fixture edited'
                                expect(right.get_by_role('button').filter(has_text='fixture.txt')).to_be_enabled(timeout=15000)
                                # Desktop -> SFTP: two files, including zero-length, one queue.
                                target.evaluate('''el=>{const dt=new DataTransfer();dt.items.add(new File(['alpha'],'a.txt'));dt.items.add(new File([],'empty.txt'));el.dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:dt}));}''')
                                expect(right.get_by_role('button').filter(has_text='empty.txt')).to_be_enabled(timeout=15000)
                                assert model['sftp_fs']['/root/folder']['a.txt']==b'alpha' and model['sftp_fs']['/root/folder']['empty.txt']==b''
                                assert len(model['sftp_calls'])==1,model['sftp_calls']
                                # Properties must never call local Admin file endpoints.
                                right.get_by_role('button').filter(has_text='fixture.txt').click()
                                files.get_by_role('button',name='Свойства' if locale=='ru' else 'Properties',exact=True).click()
                                props=files.locator('.properties-drawer');expect(props).to_be_visible()
                                props.locator('.hash-row button').click();expect(props.locator('.hash-row code')).to_have_text(__import__('hashlib').sha256(b'fixture edited').hexdigest(),timeout=15000)
                                props.get_by_role('button',name='×',exact=True).click();expect(props).to_have_count(0)
                                assert not any('/api/modules/admin/files/' in call for call in model['calls'][sftp_calls_start:]),model['calls'][sftp_calls_start:]
                                page.set_viewport_size({'width':390,'height':844});assert files.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in remote file manager';page.set_viewport_size({'width':1280,'height':900})
                                files.get_by_role('button',name='Закрыть файлы' if locale=='ru' else 'Close files',exact=True).click();expect(files).to_have_count(0)
                                print('W45G_REMOTE_FILES_FIXTURE: PASS / '+locale+' / '+transport,flush=True)
                                model['proxy_requests']=[];model['proxy_profiles']=[]
                                nas.get_by_role('button',name='Reverse Proxy Manager',exact=True).click()
                                proxy_panel=nas.locator('.rf-remote-proxy');new_profile=proxy_panel.get_by_role('button',name='Новый профиль' if locale=='ru' else 'New profile',exact=True);expect(new_profile).to_be_enabled(timeout=20000);new_profile.click()
                                proxy_panel.get_by_label('Имя профиля' if locale=='ru' else 'Profile name',exact=True).fill('rf-fixture')
                                proxy_panel.get_by_label('Домен 1' if locale=='ru' else 'Domain 1',exact=True).fill('proxy.fixture.invalid')
                                proxy_panel.get_by_role('button',name='Проверить и построить план' if locale=='ru' else 'Validate and plan',exact=True).click()
                                expect(proxy_panel.locator('.plan pre')).to_have_text('+fixture-plan',timeout=20000)
                                apply_button=proxy_panel.get_by_role('button',name='Применить' if locale=='ru' else 'Apply',exact=True);expect(apply_button).to_be_disabled()
                                assert [a['op'] for a in model['proxy_requests']]==['list','plan'],model['proxy_requests']
                                proxy_panel.get_by_label('Подтверждаю полный reload' if locale=='ru' else 'I acknowledge full reload',exact=True).check();expect(apply_button).to_be_enabled();apply_button.click()
                                expect(proxy_panel.get_by_text('Профиль применён и проверен.' if locale=='ru' else 'Profile applied and verified.',exact=True)).to_be_visible(timeout=20000)
                                assert [a['op'] for a in model['proxy_requests']]==['list','plan','apply','list'],model['proxy_requests']
                                proxy_panel.get_by_role('button',name='Инвентаризация' if locale=='ru' else 'Inventory',exact=True).click();expect(proxy_panel.get_by_text('fixture.invalid',exact=True)).to_be_visible(timeout=20000)
                                proxy_panel.get_by_role('button',name='Закрыть' if locale=='ru' else 'Close',exact=True).click();expect(proxy_panel).to_have_count(0)
                                print('W46CD_PROXY_UI_FIXTURE: PASS / '+locale+' / '+transport,flush=True)
                                # W4.7: transfer a real v2 profile through download and import.
                                nas.get_by_role('button',name='Reverse Proxy Manager',exact=True).click();proxy_panel=nas.locator('.rf-remote-proxy')
                                expect(proxy_panel.get_by_role('button',name='Экспорт JSON' if locale=='ru' else 'Export JSON',exact=True)).to_be_enabled(timeout=20000)
                                with page.expect_download() as downloaded:
                                    proxy_panel.get_by_role('button',name='Экспорт JSON' if locale=='ru' else 'Export JSON',exact=True).click()
                                proxy_doc=json.loads(Path(downloaded.value.path()).read_text(encoding='utf-8'));assert proxy_doc['format']=='routerforge-proxy-profile' and proxy_doc['profile']==model['proxy_profiles'][0]['spec'],proxy_doc
                                calls=len(model['proxy_requests']);proxy_panel.locator('input[type=file]').set_input_files({'name':'profile.json','mimeType':'application/json','buffer':json.dumps(proxy_doc).encode()})
                                expect(proxy_panel.get_by_label('Имя профиля' if locale=='ru' else 'Profile name',exact=True)).to_have_value('rf-fixture',timeout=15000)
                                assert len(model['proxy_requests'])==calls,'import must not mutate remote server'
                                proxy_panel.get_by_role('button',name='Развернуть' if locale=='ru' else 'Expand',exact=True).click();expect(proxy_panel).to_have_class(re.compile(r'\bexpanded\b'))
                                page.set_viewport_size({'width':390,'height':844});assert proxy_panel.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'),'proxy workspace overflow';page.set_viewport_size({'width':1280,'height':900})
                                proxy_panel.get_by_role('button',name='Свернуть' if locale=='ru' else 'Restore',exact=True).click();proxy_panel.get_by_role('button',name='Закрыть' if locale=='ru' else 'Close',exact=True).click();expect(proxy_panel).to_have_count(0)
                                print('W47_PROXY_TRANSFER: PASS / '+locale+' / '+transport,flush=True)
                                # W4.7UX: persistent terminal and SFTP, one short RPC, one visible workspace pane.
                                model['terminal_calls']=[];model['terminal_input']=bytearray();model['sftp_calls']=[];model['sftp_ops']=[];model['sftp_requests']=[];model['proxy_requests']=[]
                                expect(nas.locator('.rf-workspace-tabs [data-tool]')).to_have_count(5)
                                cards=nas.locator('.rf-workspace-tabs [data-tool]')
                                expect(nas.locator('.rf-workspace-tabs')).to_have_count(1)
                                assert cards.first.evaluate("e=>e.getBoundingClientRect().height<80"),'compact tab visual contract'
                                nas.get_by_role('button',name='Открыть терминал' if locale=='ru' else 'Open terminal',exact=True).click()
                                terminal=nas.locator('.rf-remote-terminal');expect(terminal.locator('.terminal-head [role=status]')).to_have_text('● Подключено' if locale=='ru' else '● Connected',timeout=20000)
                                terminal.locator('.xterm-helper-textarea').focus();page.keyboard.type('workspace');page.keyboard.press('Enter')
                                nas.get_by_role('button',name='Открыть файлы' if locale=='ru' else 'Open files',exact=True).click()
                                workspace=nas.locator('.rf-workspace');files=nas.locator('.rf-remote-files');expect(files).to_be_visible(timeout=20000)
                                expect(files.get_by_role('button').filter(has_text='fixture.txt').first).to_be_visible(timeout=20000)
                                expect(terminal).to_be_hidden();expect(terminal).to_have_count(1)
                                nas.get_by_role('button',name='Reverse Proxy Manager',exact=True).click()
                                proxy_panel=nas.locator('.rf-remote-proxy');expect(proxy_panel.get_by_role('button',name='Новый профиль' if locale=='ru' else 'New profile',exact=True)).to_be_enabled(timeout=20000)
                                expect(files).to_be_hidden();expect(files).to_have_count(1);expect(workspace.locator('.rf-tool-pane:visible')).to_have_count(1)
                                expect(workspace.locator('.rf-workspace-tabs [data-tool]')).to_have_count(5)
                                proxy_panel.get_by_role('button',name='Инвентаризация' if locale=='ru' else 'Inventory',exact=True).click();expect(proxy_panel.get_by_text('fixture.invalid',exact=True)).to_be_visible(timeout=20000)
                                assert len(model['terminal_calls'])==1 and len(model['sftp_calls'])==1 and [a['op'] for a in model['proxy_requests']]==['list','inventory'],model['proxy_requests']
                                workspace.get_by_role('button',name='Развернуть рабочую область' if locale=='ru' else 'Expand workspace',exact=True).click();expect(workspace).to_have_class(re.compile(r'\bworkspace-expanded\b'));expect(workspace.locator('.rf-workspace-tabs')).to_be_visible()
                                workspace.locator('button[data-tool=terminal]').click();expect(terminal).to_be_visible();expect(workspace.locator('.rf-workspace-tabs')).to_be_visible()
                                workspace.locator('button[data-tool=proxy]').click();expect(proxy_panel.get_by_text('fixture.invalid',exact=True)).to_be_visible()
                                workspace.get_by_role('button',name='Свернуть рабочую область' if locale=='ru' else 'Restore workspace',exact=True).click();expect(workspace).not_to_have_class(re.compile(r'\bworkspace-expanded\b'))
                                page.screenshot(path=str(work/f'workspace-{locale}-{transport}.png'),full_page=True)
                                page.set_viewport_size({'width':390,'height':844});assert workspace.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'),'workspace overflow';assert cards.first.evaluate('x=>x.scrollWidth<=x.clientWidth+2'),'tool card overflow';page.screenshot(path=str(work/f'workspace-mobile-{locale}-{transport}.png'),full_page=True);page.set_viewport_size({'width':1280,'height':900})
                                workspace.locator('button[data-tool=terminal]').click();expect(terminal).to_be_visible();expect(terminal.locator('.terminal-head [role=status]')).to_have_text('● Подключено' if locale=='ru' else '● Connected');assert len(model['terminal_calls'])==1
                                terminal.locator('.xterm-helper-textarea').focus();page.keyboard.type('pwd');page.keyboard.press('Enter')
                                for _ in range(20):
                                    if b'workspace\r' in model['terminal_input'] and b'pwd\r' in model['terminal_input']:break
                                    page.wait_for_timeout(50)
                                assert b'workspace\r' in model['terminal_input'] and b'pwd\r' in model['terminal_input'],model['terminal_input']
                                workspace.locator('button[data-tool=files]').click();expect(files).to_be_visible();assert len(model['sftp_calls'])==1
                                files.get_by_role('button',name='Закрыть файлы' if locale=='ru' else 'Close files',exact=True).click();expect(files).to_have_count(0)
                                workspace.locator('button[data-tool=proxy]').click();expect(proxy_panel.get_by_text('fixture.invalid',exact=True)).to_be_visible();assert [a['op'] for a in model['proxy_requests']]==['list','inventory']
                                # A failed read must not masquerade as an empty or usable catalogue.
                                proxy_panel.get_by_role('button',name='Профили' if locale=='ru' else 'Profiles',exact=True).click()
                                new_profile=proxy_panel.get_by_role('button',name='Новый профиль' if locale=='ru' else 'New profile',exact=True);expect(new_profile).to_be_enabled()
                                model['proxy_rejected_requests']=[]
                                model['proxy_reject']=True
                                proxy_panel.get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                                expect(proxy_panel.get_by_role('alert')).to_contain_text(re.compile(r'PROXY_(?:CONNECTION_CLOSED|TRANSPORT_FAILED)'),timeout=20000)
                                expect(new_profile).to_be_disabled();expect(proxy_panel.get_by_text('Собственные профили (—)' if locale=='ru' else 'Owned profiles (—)',exact=True)).to_be_visible()
                                assert model['proxy_rejected_requests']==[{'op':'list'}],model['proxy_rejected_requests']
                                model['proxy_reject']=False
                                proxy_panel.get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click();expect(new_profile).to_be_enabled(timeout=20000);expect(proxy_panel.get_by_role('alert')).to_have_count(0)
                                assert [a['op'] for a in model['proxy_requests']]==['list','inventory','list']
                                proxy_panel.get_by_role('button',name='Закрыть' if locale=='ru' else 'Close',exact=True).click();expect(proxy_panel).to_have_count(0);expect(terminal).to_be_visible()
                                terminal.get_by_role('button',name='Закрыть терминал' if locale=='ru' else 'Close terminal',exact=True).click();expect(workspace.locator('.rf-tool-pane')).to_have_count(0);expect(workspace.get_by_role('button',name='Обзор' if locale=='ru' else 'Overview',exact=True)).to_have_attribute('aria-pressed','true')
                                print('W47UX_WORKSPACE_PERSISTENCE: PASS / '+locale+' / '+transport,flush=True)
                                # W4.7S: one read-only inventory RPC, no mutations.
                                model['software_update_job']=None;model['software_update_reopened']=False;model['software_package_job']=None;model['software_package_reopened']=False;model['rfs_fixture_channel']='main' if transport=='https' else 'dev'
                                before=len(model['proxy_requests'])
                                nas.get_by_role('button',name='Software Manager',exact=True).click()
                                software=nas.locator('.rf-remote-software');expect(software.get_by_text('3x-ui',exact=True)).to_be_visible(timeout=20000)
                                expect(software.get_by_text('1.2 → 1.3',exact=True)).to_be_visible()
                                # W4.7SM: bounded journals, simulation, explicit service plan and apply fixture.
                                software.get_by_role('button',name='Журнал x-ui.service' if locale=='ru' else 'Journal x-ui.service',exact=True).click()
                                expect(software.get_by_text('fixture journal entry',exact=True)).to_be_visible(timeout=20000)
                                software.get_by_role('button',name='Закрыть сведения' if locale=='ru' else 'Close details',exact=True).click()
                                software.get_by_role('button',name='План APT nginx' if locale=='ru' else 'APT plan nginx',exact=True).click()
                                expect(software.get_by_text('Установка / обновление · nginx' if locale=='ru' else 'Install / upgrade · nginx',exact=True)).to_be_visible(timeout=20000)
                                software.get_by_role('button',name='Закрыть сведения' if locale=='ru' else 'Close details',exact=True).click()
                                software.get_by_role('button',name='Перезапустить nginx.service' if locale=='ru' else 'Restart nginx.service',exact=True).click()
                                execute=software.get_by_role('button',name='Выполнить операцию' if locale=='ru' else 'Execute operation',exact=True)
                                expect(execute).to_be_disabled(timeout=20000)
                                assert model['proxy_requests'][-1]=={'op':'software-service-plan','name':'nginx.service','action':'restart'}
                                software.get_by_role('checkbox',name='Подтверждаю операцию и возможный перерыв' if locale=='ru' else 'I confirm the operation and possible interruption',exact=True).check()
                                expect(execute).to_be_enabled();execute.click()
                                expect(software.get_by_text(re.compile('Выполнено, состояние проверено' if locale=='ru' else 'Applied, state verified'))).to_be_visible(timeout=20000)
                                expect(software.get_by_text('3x-ui',exact=True)).to_be_visible(timeout=20000)
                                assert [a['op'] for a in model['proxy_requests'][before:]]==['software-inventory','software-journal','software-apt-plan','software-service-plan','software-service-apply','software-inventory'],model['proxy_requests'][before:]
                                print('W47SM_SOFTWARE_MANAGEMENT: PASS / '+locale+' / '+transport,flush=True)
                                expect(software.get_by_text('fixture-oneshot.service',exact=True)).to_have_count(0)
                                software.locator('button[data-category=service]').click();expect(software.get_by_text('fixture-oneshot.service',exact=True).first).to_be_visible()
                                expect(software.get_by_text('Завершено' if locale=='ru' else 'Completed',exact=True)).to_be_visible()
                                software.locator('button[data-category=application]').click();expect(software.get_by_text('3x-ui',exact=True)).to_be_visible()
                                software.get_by_label('Только обновления' if locale=='ru' else 'Updates only',exact=True).check()
                                expect(software.get_by_text('3x-ui',exact=True)).to_have_count(0);expect(software.get_by_text('Nginx',exact=True)).to_be_visible()
                                page.set_viewport_size({'width':390,'height':844});assert software.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'),'software workspace overflow';page.set_viewport_size({'width':1280,'height':900})
                                software.get_by_role('button',name='Проверить обновления' if locale=='ru' else 'Check updates',exact=True).click();expect(software.get_by_text('RouterForge Server',exact=True)).to_be_visible(timeout=20000)
                                expect(software.get_by_text('Доступна новая ревизия' if locale=='ru' else 'New revision available',exact=False)).to_be_visible()
                                # W4.7SU: no start before confirmation; one fixed job, status after reopening.
                                software.get_by_role('button',name='План обновления RFS' if locale=='ru' else 'RFS update plan',exact=True).click()
                                panel=software.get_by_role('region',name='Обновление RFS' if locale=='ru' else 'RFS update',exact=True)
                                expect(panel.get_by_text('CI #42',exact=False)).to_be_visible(timeout=20000)
                                start_update=panel.get_by_role('button',name='Начать обновление RFS' if locale=='ru' else 'Start RFS update',exact=True)
                                expect(start_update).to_be_disabled()
                                assert model['proxy_requests'][-1]=={'op':'software-update-plan'}
                                panel.get_by_role('checkbox',name='Подтверждаю обновление RFS' if locale=='ru' else 'I confirm the RFS update',exact=True).check()
                                start_update.click()
                                expect(panel.get_by_role('status')).to_have_text('В очереди' if locale=='ru' else 'Queued',timeout=20000)
                                software.get_by_role('button',name='Закрыть приложения' if locale=='ru' else 'Close software',exact=True).click();expect(software).to_have_count(0)
                                assert model['software_update_job']['phase']=='queued'
                                nas.get_by_role('button',name='Software Manager',exact=True).click()
                                software=nas.locator('.rf-remote-software');panel=software.get_by_role('region',name='Обновление RFS' if locale=='ru' else 'RFS update',exact=True)
                                expect(panel.get_by_role('status')).to_have_text('Обновлено' if locale=='ru' else 'Updated',timeout=20000)
                                expect(software.get_by_text('b'*12,exact=True)).to_be_visible(timeout=20000)
                                assert [a['op'] for a in model['proxy_requests'][before:]].count('software-update-start')==1
                                print('W47SU_RFS_UPDATE: PASS / '+locale+' / '+transport+' / '+model['rfs_fixture_channel'],flush=True)
                                hist=software.locator('[data-rfs-history]');expect(hist).to_be_visible(timeout=20000);hist.locator('summary').click();expect(hist.get_by_text('2.903 s',exact=True)).to_be_visible()
                                expect(software.get_by_role('button',name='Установить обновление nginx' if locale=='ru' else 'Install update nginx',exact=True)).to_have_count(0)
                                expect(software.get_by_text('Установка APT отключена до аппаратной приёмки.' if locale=='ru' else 'APT installation disabled pending live acceptance.',exact=True)).to_be_visible()
                                software.get_by_role('button',name='Закрыть приложения' if locale=='ru' else 'Close software',exact=True).click();expect(software).to_have_count(0)
                                # A pre-existing job from an older engine is still observable/recoverable.
                                model['software_package_job']={'id':'f'*32,'name':'nginx','installed':'1.2','candidate':'1.3','phase':'queued','startedAt':1,'updatedAt':1,'error':None,'backupPrepared':False,'observedVersion':None}
                                nas.get_by_role('button',name='Software Manager',exact=True).click()
                                software=nas.locator('.rf-remote-software');pkg=software.get_by_role('region',name='Обновление пакета' if locale=='ru' else 'Package update',exact=True)
                                expect(pkg.get_by_role('status')).to_have_text('Обновлено' if locale=='ru' else 'Updated',timeout=20000)
                                expect(software.get_by_text('nginx · 1.3',exact=True)).to_be_visible(timeout=20000)
                                assert [a['op'] for a in model['proxy_requests'][before:]].count('software-package-start')==0
                                print('W47SA_PACKAGE_UPDATE_AND_HISTORY: PASS / PREBETA READ-ONLY + LEGACY JOB / '+locale+' / '+transport,flush=True)
                                software.get_by_role('button',name='Закрыть приложения' if locale=='ru' else 'Close software',exact=True).click();expect(software).to_have_count(0)
                                assert [a['op'] for a in model['proxy_requests'][before:] if a['op'] not in ('software-update-status','software-package-status')]==['software-inventory','software-journal','software-apt-plan','software-service-plan','software-service-apply','software-inventory','software-check-updates','software-update-plan','software-update-start','software-inventory','software-inventory','software-inventory','software-inventory'],model['proxy_requests'][before:]
                                # W4.10: enumerate all packages and explicitly run a supported update.
                                model['software_package_enabled']=True;model['software_package_job']=None;model['software_package_reopened']=False
                                before_apt=len(model['proxy_requests'])
                                nas.get_by_role('button',name='Software Manager',exact=True).click()
                                software=nas.locator('.rf-remote-software')
                                catalog=software.locator('[data-apt-catalog]');expect(catalog).to_be_visible(timeout=20000);catalog.locator('summary').click()
                                catalog.get_by_role('button',name='Показать пакеты' if locale=='ru' else 'Show packages',exact=True).click()
                                expect(catalog.get_by_text('bash',exact=True)).to_be_visible(timeout=20000)
                                expect(catalog.get_by_role('button',name='Установить обновление bash' if locale=='ru' else 'Install update bash',exact=True)).to_have_count(0)
                                catalog.get_by_role('button',name='План APT bash' if locale=='ru' else 'APT plan bash',exact=True).click()
                                details=software.get_by_role('region',name='Операция приложения' if locale=='ru' else 'Software operation',exact=True)
                                expect(details.get_by_text('5.1 → 5.2',exact=True)).to_be_visible(timeout=20000)
                                details.get_by_role('button',name='Закрыть сведения' if locale=='ru' else 'Close details',exact=True).click()
                                catalog.get_by_role('button',name='Установить обновление nginx' if locale=='ru' else 'Install update nginx',exact=True).click()
                                pkg=software.get_by_role('region',name='Обновление пакета' if locale=='ru' else 'Package update',exact=True)
                                expect(pkg.get_by_text('nginx · 1.2 → 1.3',exact=True)).to_be_visible(timeout=20000)
                                assert not any(a['op']=='software-package-start' for a in model['proxy_requests'][before_apt:])
                                pkg.get_by_role('checkbox').check()
                                pkg.get_by_role('button',name='Начать обновление пакета' if locale=='ru' else 'Start package update',exact=True).click()
                                expect(pkg.get_by_role('status')).to_have_text('В очереди' if locale=='ru' else 'Queued',timeout=20000)
                                software.get_by_role('button',name='Закрыть приложения' if locale=='ru' else 'Close software',exact=True).click();expect(software).to_have_count(0)
                                nas.get_by_role('button',name='Software Manager',exact=True).click();software=nas.locator('.rf-remote-software');pkg=software.get_by_role('region',name='Обновление пакета' if locale=='ru' else 'Package update',exact=True)
                                expect(pkg.get_by_role('status')).to_have_text('Обновлено' if locale=='ru' else 'Updated',timeout=20000)
                                assert [a['op'] for a in model['proxy_requests'][before_apt:]].count('software-package-start')==1
                                software.get_by_role('button',name='Закрыть приложения' if locale=='ru' else 'Close software',exact=True).click();expect(software).to_have_count(0)
                                model['software_package_enabled']=False
                                print('W410_APT_CATALOG_AND_UPDATE: PASS / '+locale+' / '+transport,flush=True)
                                # W4.9C: independent backup workspace, task configuration, durable job and isolated restore.
                                model['backup_calls']=[];model['backup_runs']=[];model['backup_finish']=False;model['backup_nas']=None;model['backup_sftp']=None;model['backup_direct']=False;model['backup_rff']=None;model['portable_catalog']=[];model['portable_wire']=b'RFRFF\n'+bytes(range(256))*8193
                                model['backup_tasks']=[{'id':'fixture-task','profile':'fixture-store','mode':'config','schedule':'manual','paths':[],'retention':{'last':1}}]
                                nas.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click()
                                backup=nas.locator('.rf-remote-backup');create=backup.get_by_role('button',name='Создать копию' if locale=='ru' else 'Create backup',exact=True)
                                expect(create).to_be_enabled(timeout=20000)
                                backup.get_by_role('button',name='Новое задание' if locale=='ru' else 'New task',exact=True).click()
                                backup.get_by_label('Имя задания' if locale=='ru' else 'Task ID',exact=True).fill('fixture-new')
                                backup.get_by_label('Что сохраняем' if locale=='ru' else 'Backup scope',exact=True).select_option('config')
                                task_form=backup.locator('form.rb-form')
                                expect(task_form).to_have_count(1)
                                expect(task_form.locator('[name=id]')).to_have_value('fixture-new')
                                expect(task_form.locator('[name=profile]')).to_have_value('fixture-store')
                                expect(task_form.locator('[name=mode]')).to_have_value('config')
                                save_task=backup.get_by_role('button',name='Сохранить задание' if locale=='ru' else 'Save task',exact=True)
                                expect(save_task).to_be_enabled();save_task.click()
                                try:
                                    expect(backup.get_by_text('fixture-new',exact=True)).to_be_visible(timeout=20000)
                                    assert model['backup_calls'].count('task-save')==1,model['backup_calls']
                                except Exception:
                                    print('W49C_TASK_SAVE_DIAGNOSTIC:',json.dumps({'rpc_actions':model['backup_calls'],'url':page.url,'panel':backup.inner_text(timeout=3000)},ensure_ascii=False),flush=True)
                                    raise
                                backup.locator('.rb-panel').filter(has=page.get_by_text('fixture-task',exact=True)).get_by_role('button',name='Создать копию' if locale=='ru' else 'Create backup',exact=True).click()
                                assert 'start' not in model['backup_calls']
                                backup.get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click()
                                expect(backup.get_by_text('50.0%',exact=False)).to_be_visible(timeout=20000)
                                page.set_viewport_size({'width':390,'height':844});assert backup.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'),'backup workspace overflow';page.set_viewport_size({'width':1280,'height':900})
                                backup.get_by_role('button',name='Закрыть бэкапы' if locale=='ru' else 'Close backups',exact=True).click();expect(backup).to_have_count(0)
                                model['backup_finish']=True
                                nas.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click()
                                backup=nas.locator('.rf-remote-backup');expect(backup.get_by_role('button',name='Снимки' if locale=='ru' else 'Snapshots',exact=True)).to_be_enabled(timeout=20000)
                                backup.get_by_role('button',name='Снимки' if locale=='ru' else 'Snapshots',exact=True).click()
                                restore=backup.get_by_role('button',name='Восстановить' if locale=='ru' else 'Restore',exact=True);expect(restore).to_be_enabled(timeout=20000);restore.click()
                                assert 'restore' not in model['backup_calls'];backup.get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click()
                                expect(backup.get_by_text('/var/lib/routerforge-server/backup-engine/restores/fixture',exact=False)).to_be_visible(timeout=20000)
                                assert model['backup_calls'].count('start')==1 and model['backup_calls'].count('restore')==1
                                backup.get_by_role('button',name='Закрыть бэкапы' if locale=='ru' else 'Close backups',exact=True).click();expect(backup).to_have_count(0)
                                nas.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click()
                                backup=nas.locator('.rf-remote-backup')
                                storage=backup.locator('nav.rb-tabs').get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True)
                                expect(storage).to_be_enabled(timeout=20000);storage.click()
                                add=backup.get_by_role('button',name='Подключить хранилище' if locale=='ru' else 'Connect storage',exact=True)
                                expect(add).to_be_enabled(timeout=20000);add.click()
                                form=backup.locator('form.rb-form')
                                form.get_by_label('Имя хранилища' if locale=='ru' else 'Repository ID',exact=True).fill('nas-fixture')
                                form.get_by_label('Тип' if locale=='ru' else 'Backend',exact=True).select_option('smb')
                                form.get_by_label('Адрес репозитория' if locale=='ru' else 'Repository address',exact=True).fill('//nas.example/backups')
                                form.get_by_label('Каталог репозитория внутри NAS' if locale=='ru' else 'Repository directory within NAS',exact=True).fill('rfs-fixture')
                                form.get_by_label('Пользователь SMB' if locale=='ru' else 'SMB username',exact=True).fill('fixture-user')
                                form.get_by_label('Пароль SMB' if locale=='ru' else 'SMB password',exact=True).fill('fixture-smb')
                                form.get_by_label('Пароль хранилища' if locale=='ru' else 'Storage password',exact=True).fill('fixture-restic')
                                form.get_by_label('Повтор пароля' if locale=='ru' else 'Repeat password',exact=True).fill('fixture-restic')
                                form.locator('input[type=checkbox]').check()
                                form.get_by_role('button',name='Подключить' if locale=='ru' else 'Connect',exact=True).click()
                                try:
                                    expect(backup.get_by_text('nas-fixture · SMB',exact=True)).to_be_visible(timeout=20000)
                                    assert model['backup_calls'].count('profile-add')==1
                                except Exception:
                                    # Only fixture action names and UI alert text; do not dump credential payloads or input values.
                                    print('W411_NAS_DIAGNOSTIC:',json.dumps({'rpc_actions':model['backup_calls'],'alert':backup.get_by_role('alert').all_text_contents(),'form_open':form.count()},ensure_ascii=False),flush=True)
                                    raise
                                assert 'fixture-smb' not in backup.inner_text() and 'fixture-restic' not in backup.inner_text()
                                backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                                expect(backup.get_by_text('nas-fixture · SMB',exact=True)).to_be_visible(timeout=20000)
                                # Managed SFTP: nonstandard port, confirmed host key, directory browse, no manual alias.
                                add.click();form=backup.locator('form.rb-form');expect(backup.locator('dialog.rf-settings-dialog[open]')).to_have_count(1)
                                form.get_by_label('Имя хранилища' if locale=='ru' else 'Repository ID',exact=True).fill('DSNAS')
                                form.get_by_label('Тип' if locale=='ru' else 'Backend',exact=True).select_option('sftp')
                                form.locator('input[name=sftpHost]').fill('nas.example');form.locator('input[name=sftpPort]').fill('22022')
                                assert form.locator('[name=id]').evaluate("el=>el.validity.valid&&!el.matches(':user-invalid')&&el.getAttribute('aria-invalid')!=='true'")
                                form.locator('input[name=sftpUser]').fill('fixture-user');form.locator('input[name=sftpSecret]').fill('fixture-sftp')
                                form.get_by_role('button',name='Проверить сервер' if locale=='ru' else 'Check server',exact=True).click()
                                trust=form.locator('input[name=sftpTrust]');expect(trust).to_be_visible(timeout=20000);trust.check();expect(form.locator('select[name=sftpFingerprint]')).to_have_count(0)
                                form.get_by_role('button',name='Проверить и открыть каталог' if locale=='ru' else 'Test connection and browse',exact=True).click()
                                folder=form.get_by_role('button',name='Backups',exact=True);expect(folder).to_be_visible(timeout=20000);folder.click()
                                expect(form.get_by_role('button',name='Server',exact=True)).to_be_visible(timeout=20000)
                                form.locator('input[name=repository]').fill('/Backups//Restic/')
                                form.locator('input[name=password]').fill('fixture-restic');form.locator('input[name=repeat]').fill('fixture-restic')
                                form.locator('input[name=initialize]').check();form.get_by_role('button',name='Подключить' if locale=='ru' else 'Connect',exact=True).click()
                                expect(backup.get_by_text('DSNAS · SFTP',exact=True)).to_be_visible(timeout=20000)
                                assert 'fixture-sftp' not in backup.inner_text() and 'fixture-restic' not in backup.inner_text()
                                assert model['backup_calls'].count('sftp-probe')==1 and model['backup_calls'].count('sftp-browse')==2
                                # Portable workflow: NAS selection, background worker, native download and import.
                                backup.get_by_role('button',name='Снимки' if locale=='ru' else 'Snapshots',exact=True).click()
                                portable=backup.get_by_role('button',name='Создать RFF' if locale=='ru' else 'Create RFF',exact=True)
                                expect(portable).to_be_enabled(timeout=20000);portable.click()
                                form=backup.locator('form.rb-form');form.get_by_role('checkbox').uncheck();form.locator('select[name=storage]').select_option('nas:nas-fixture')
                                form.get_by_role('button',name='Продолжить' if locale=='ru' else 'Continue',exact=True).click()
                                expect(backup.get_by_text('e'*32,exact=True)).to_be_visible(timeout=20000)
                                # Explicitly disable the Chromium-only picker; native download must still work.
                                page.evaluate("()=>{window.showSaveFilePicker=undefined;}")
                                with page.expect_download(timeout=30000) as event:
                                    backup.get_by_role('button',name='Скачать на компьютер' if locale=='ru' else 'Download to computer',exact=True).click()
                                download=event.value;assert download.suggested_filename=='server-'+'e'*32+'.rff'
                                import hashlib
                                assert hashlib.sha256(Path(download.path()).read_bytes()).hexdigest()==hashlib.sha256(model['portable_wire']).hexdigest()
                                backup.get_by_role('button',name='Импортировать RFF' if locale=='ru' else 'Import RFF',exact=True).click()
                                form=backup.locator('form.rb-form');form.locator('input[type=file]').set_input_files({'name':'portable.rff','mimeType':'application/octet-stream','buffer':model['portable_wire']})
                                form.get_by_role('button',name='Продолжить' if locale=='ru' else 'Continue',exact=True).click()
                                expect(backup.get_by_text('f'*32,exact=True)).to_be_visible(timeout=30000)
                                assert model['backup_calls'].count('portable-export-start')==1 and model['backup_calls'].count('portable-import')==1 and model['backup_calls'].count('portable-download')==1
                                print('W411_PORTABLE_BROWSER: PASS / '+locale+' / '+transport,flush=True)
                                # New capability: direct RFF storage and task, no password on storage form.
                                model['backup_direct']=True
                                backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                                backup.locator('nav.rb-tabs').get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click()
                                add=backup.get_by_role('button',name='Подключить хранилище' if locale=='ru' else 'Connect storage',exact=True)
                                expect(add).to_be_enabled(timeout=20000);add.click();form=backup.locator('form.rb-form')
                                expect(form.locator('[name=profile-format]')).to_have_value('rff')
                                expect(form.locator('[name=password]')).to_have_count(0)
                                form.locator('[name=id]').fill('rff-fixture');form.locator('[name=repository]').fill('/srv/rff');form.locator('[name=initialize]').check()
                                form.get_by_role('button',name='Подключить' if locale=='ru' else 'Connect',exact=True).click()
                                expect(backup.get_by_text('rff-fixture · '+('Локальное' if locale=='ru' else 'Local'),exact=True)).to_be_visible(timeout=20000)
                                backup.locator('nav.rb-tabs').get_by_role('button',name='Задания' if locale=='ru' else 'Tasks',exact=True).click()
                                backup.get_by_role('button',name='Новое задание' if locale=='ru' else 'New task',exact=True).click();form=backup.locator('form.rb-form')
                                form.locator('[name=id]').fill('FULL');form.locator('[name=profile]').select_option('rff-fixture');form.locator('[name=mode]').select_option('full');form.locator('[name=schedule]').select_option('daily')
                                assert form.locator('[name=id]').evaluate("el=>el.validity.valid&&!el.matches(':user-invalid')&&el.getAttribute('aria-invalid')!=='true'")
                                expect(form.locator('[name=paths]')).to_have_count(0)
                                expect(form.locator('[name=format]')).to_have_value('rff');expect(form.locator('[name=keep]')).to_have_value('7');expect(form.locator('[name=rff-encrypted]')).not_to_be_checked()
                                form.locator('[name=compression]').select_option('maximum')
                                form.locator('[name=rff-encrypted]').check();expect(form.locator('[name=rff-key]')).to_be_visible();form.locator('[name=rff-encrypted]').uncheck();expect(form.locator('[name=rff-key]')).to_have_count(0)
                                form.get_by_role('button',name='Сохранить задание' if locale=='ru' else 'Save task',exact=True).click()
                                expect(backup.get_by_text('FULL',exact=True)).to_be_visible(timeout=20000)
                                model['backup_finish']=False
                                backup.locator('.rb-panel').filter(has=page.get_by_text('FULL',exact=True)).get_by_role('button',name='Создать копию' if locale=='ru' else 'Create backup',exact=True).click()
                                backup.get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click()
                                progress=backup.get_by_test_id('rff-phase-progress')
                                expect(progress.locator('[aria-current=step]')).to_contain_text('Создание и сжатие RFF' if locale=='ru' else 'Creating and compressing RFF',timeout=20000)
                                expect(progress).to_contain_text('1.0 KiB')
                                expect(progress.locator('progress')).not_to_have_attribute('value',re.compile('.+'))
                                model['backup_runs'][0]['progress'].update(phase='upload',bytes_done=512,total_bytes=1024,phase_seconds=3,archive_size=1024)
                                expect(progress.locator('[aria-current=step]')).to_contain_text('Передача на NAS' if locale=='ru' else 'Uploading to NAS',timeout=20000)
                                expect(progress).to_contain_text('50.0%')
                                backup.get_by_role('button',name='Закрыть бэкапы' if locale=='ru' else 'Close backups',exact=True).click();expect(backup).to_have_count(0)
                                nas.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click()
                                backup=nas.locator('.rf-remote-backup');progress=backup.get_by_test_id('rff-phase-progress')
                                expect(progress).to_contain_text('50.0%',timeout=20000)
                                model['backup_runs'][0].update(state='success',result_archive='f'*32,storage='nas:rff-fixture')
                                model['backup_runs'][0]['progress'].update(phase='rotate')
                                backup.locator('nav.rb-tabs').get_by_role('button',name='Операции' if locale=='ru' else 'Operations',exact=True).click()
                                expect(progress).to_contain_text('Архив сохранён и проверен' if locale=='ru' else 'Archive saved and verified',timeout=20000)
                                print('W413_RFF_PHASE_PROGRESS: PASS / '+locale+' / '+transport,flush=True)
                                print('W411_DIRECT_RFF_UI: PASS / '+locale+' / '+transport,flush=True)

                                backup.get_by_role('button',name='Закрыть бэкапы' if locale=='ru' else 'Close backups',exact=True).click();expect(backup).to_have_count(0)
                                print('W411_NAS_UI: PASS / '+locale+' / '+transport,flush=True)
                                print('W49C_BACKUP_WORKSPACE: PASS / '+locale+' / '+transport,flush=True)
                                print('W47S_SOFTWARE_INVENTORY: PASS / '+locale+' / '+transport,flush=True)
                                print('W45F_REMOTE_SFTP_FIXTURE: PASS / '+locale+' / '+transport,flush=True)
                                # Reopen the credential form, which is intentionally unmounted outside Connections.
                                click('Подключения','Connections')
                                row.get_by_role('button',name='Учётные данные SSH' if locale=='ru' else 'SSH credentials',exact=True).click()
                                expect(profile.get_by_text('Профиль сохранён' if locale=='ru' else 'Profile stored',exact=True)).to_be_visible(timeout=15000)
                                profile.get_by_role('button',name='Изменить профиль' if locale=='ru' else 'Edit profile',exact=True).click()
                                expect(user).to_have_value('');expect(profile.get_by_label('Пароль SSH' if locale=='ru' else 'SSH password',exact=True)).to_have_value('')
                                user.fill('fixture-user')
                                method=profile.get_by_role('combobox',name='Метод входа' if locale=='ru' else 'Authentication method',exact=True)
                                expect(method).to_have_count(1)
                                expect(method).to_be_visible()
                                method.select_option('private-key')
                                expect(method).to_have_value('private-key')
                                profile.get_by_label('Приватный ключ SSH (PEM / OpenSSH)' if locale=='ru' else 'SSH private key (PEM / OpenSSH)',exact=True).fill('-----BEGIN OPENSSH PRIVATE KEY-----\nZml4dHVyZQ==\n-----END OPENSSH PRIVATE KEY-----')
                                profile.get_by_label('Passphrase (необязательно)' if locale=='ru' else 'Passphrase (optional)',exact=True).fill('fixture-passphrase')
                                profile.get_by_role('button',name='Сохранить профиль' if locale=='ru' else 'Save profile',exact=True).click()
                                expect(user).to_have_count(0);expect(profile.locator('small').filter(has_text=re.compile('^'+('Приватный ключ' if locale=='ru' else 'Private key')+'$'))).to_be_visible(timeout=15000)
                                profile.get_by_role('button',name='Удалить профиль' if locale=='ru' else 'Remove profile',exact=True).click()
                                profile.get_by_role('button',name='Подтвердить удаление' if locale=='ru' else 'Confirm removal',exact=True).click()
                                expect(profile.get_by_text('Профиль удалён' if locale=='ru' else 'Profile removed',exact=True)).to_be_visible(timeout=15000)
                                assert model['credential_actions']==['status','save','status','save','remove'],model['credential_actions']
                                assert not page.evaluate("() => ['fixture-password','fixture-passphrase','fixture-user'].some(s=>JSON.stringify(localStorage).includes(s)||JSON.stringify(sessionStorage).includes(s))")
                                assert not errors,errors;assert not transport_errors,transport_errors
                                if transport=='lan':
                                    expect(row.locator('.rf-ssh-setup').get_by_text('Локальный HTTP: данные передаются без транспортного шифрования.' if locale=='ru' else 'Local HTTP: data is transmitted without transport encryption.',exact=True)).to_have_count(1)
                                    row.get_by_role('button',name='Доверие SSH' if locale=='ru' else 'SSH host trust',exact=True).click()
                                    trust=row.locator('.ssh-trust')
                                    expect(trust.get_by_text('SHA256:'+'A'*43,exact=True)).to_be_visible(timeout=15000)
                                    trust.get_by_role('button',name='Отозвать доверие' if locale=='ru' else 'Forget trusted key',exact=True).click()
                                    trust.get_by_role('button',name='Подтвердить отзыв' if locale=='ru' else 'Confirm revocation',exact=True).click()
                                    trust.get_by_role('button',name='Проверить ключ сервера' if locale=='ru' else 'Check server key',exact=True).click()
                                    entry=trust.get_by_label('Независимо проверенный fingerprint' if locale=='ru' else 'Independently verified fingerprint',exact=True)
                                    expect(entry).to_be_visible(timeout=15000)
                                    submit=trust.get_by_role('button',name='Подтвердить доверие' if locale=='ru' else 'Trust verified key',exact=True)
                                    entry.fill('B'*43);expect(submit).to_be_disabled()
                                    entry.fill('A'*43);expect(submit).to_be_enabled()
                                    entry.fill('256 SHA256:'+'A'*43+' fixture (ED25519)');expect(submit).to_be_enabled()
                                    submit.click()
                                    expect(profile.get_by_text('Профиль не сохранён' if locale=='ru' else 'No profile stored',exact=True)).to_be_visible(timeout=15000)
                                    rfs=nas.locator('.rf-connection').filter(has=page.get_by_text('RFS API',exact=True));rfs.get_by_role('button',name='Настроить токен' if locale=='ru' else 'Configure token',exact=True).click()
                                    expect(pane.get_by_label('Новый токен' if locale=='ru' else 'New token',exact=True)).to_be_visible(timeout=15000)
                                    expect(pane.locator('.rf-editor').get_by_text('Локальный HTTP: данные передаются без транспортного шифрования.' if locale=='ru' else 'Local HTTP: data is transmitted without transport encryption.',exact=True)).to_be_visible()
                                    click('Закрыть','Close')
                                    print('W45C_LOCAL_IP_HTTP_FIXTURE: PASS / '+locale,flush=True)
                                else:
                                    print('W45C_SSH_CREDENTIAL_HTTPS_FIXTURE: PASS / '+locale,flush=True)
                                # W4.7: real UI import, explicit preview/confirmation, idempotent reimport.
                                click('← Все серверы','← All servers');expect(pane.locator('.rf-overview')).to_be_visible()
                                did='11111111-1111-4111-8111-111111111111';cid='22222222-2222-4222-8222-222222222222';eid='33333333-3333-4333-8333-333333333333'
                                snapshot={'format':'routerforge-server-catalog','schemaVersion':1,'source':{'generation':41,'etag':'source-etag'},'omittedCustomPaths':0,'devices':[{'id':did,'name':'Imported VPS','kind':'linux','tags':['transfer'],'enabled':True,'revision':9}],'connections':[{'id':cid,'deviceId':did,'protocol':'https','adapterId':'rfs-api','transport':'direct','endpoints':[{'id':eid,'scope':'external','scheme':'https','host':'transfer.example.org','port':2233,'priority':0,'trustProfileRef':None}],'credentialRef':None,'enabled':True,'purpose':'monitor','timeoutMs':5000}],'checkPolicies':[{'connectionId':cid,'intervalSec':60,'timeoutMs':3000,'maxRetries':0,'backoffSec':30,'enabled':True}]}
                                upload={'name':'catalog.json','mimeType':'application/json','buffer':json.dumps(snapshot).encode()}
                                before=len(model['mutations']);click('Перенос каталогов','Catalogue transfer');transfer=pane.locator('.rf-server-transfer');expect(transfer.locator('input[type=file]')).to_be_enabled(timeout=15000);transfer.locator('input[type=file]').set_input_files(upload)
                                plan_button=transfer.get_by_role('button',name='Проверить план импорта' if locale=='ru' else 'Validate import plan',exact=True);expect(plan_button).to_be_enabled(timeout=15000);assert len(model['mutations'])==before
                                plan_button.click();save=transfer.get_by_role('button',name='Сохранить импорт' if locale=='ru' else 'Save import',exact=True);expect(save).to_be_disabled(timeout=15000);assert model['mutations'][before:]==['preview']
                                transfer.get_by_label('Подтверждаю показанные изменения' if locale=='ru' else 'I acknowledge the reviewed changes',exact=True).check();expect(save).to_be_enabled();save.click()
                                expect(pane.get_by_role('heading',name='Imported VPS',exact=True)).to_be_visible(timeout=15000);assert model['mutations'][before:]==['preview','save'],model['mutations']
                                assert next(d for d in model['foundation']['devices'] if d['id']==did)['enabled'] is False
                                imported=next(c for c in model['foundation']['connections'] if c['id']==cid);assert imported['enabled'] is False and imported['credentialRef'] is None and imported['endpoints'][0]['trustProfileRef'] is None
                                assert next(p for p in model['foundation']['checkPolicies'] if p['connectionId']==cid)['enabled'] is False
                                click('Перенос каталогов','Catalogue transfer');transfer=pane.locator('.rf-server-transfer');expect(transfer.locator('input[type=file]')).to_be_enabled(timeout=15000);transfer.locator('input[type=file]').set_input_files(upload)
                                expect(transfer.get_by_text('Нет изменений для сохранения.' if locale=='ru' else 'No changes to save.',exact=True)).to_be_visible(timeout=15000);expect(transfer.get_by_role('button',name='Проверить план импорта' if locale=='ru' else 'Validate import plan',exact=True)).to_be_disabled()
                                transfer.get_by_role('button',name='Снять выбор' if locale=='ru' else 'Clear selection',exact=True).click();transfer.get_by_role('checkbox',name=re.compile('Imported VPS')).check()
                                with page.expect_download() as downloaded:
                                    transfer.get_by_role('button',name='Экспортировать JSON' if locale=='ru' else 'Export JSON',exact=True).click()
                                exported=json.loads(Path(downloaded.value.path()).read_text(encoding='utf-8'));assert [d['id'] for d in exported['devices']]==[did] and exported['connections'][0]['credentialRef'] is None and exported['connections'][0]['endpoints'][0]['trustProfileRef'] is None
                                # Explicit conflict choice, then reject a stale revision without save.
                                modified=copy.deepcopy(snapshot);modified['devices'][0]['name']='Updated VPS'
                                transfer.locator('input[type=file]').set_input_files({'name':'conflict.json','mimeType':'application/json','buffer':json.dumps(modified).encode()})
                                expect(transfer.locator('.rows .row').filter(has_text='Updated VPS')).to_be_visible(timeout=15000)
                                choice=transfer.get_by_label('Разрешение конфликта' if locale=='ru' else 'Conflict resolution',exact=True);expect(choice).to_have_value('local',timeout=15000)
                                expect(choice).to_have_count(1)
                                plan_button=transfer.get_by_role('button',name='Проверить план импорта' if locale=='ru' else 'Validate import plan',exact=True);expect(plan_button).to_be_disabled();choice.select_option('source');expect(plan_button).to_be_enabled();plan_button.click()
                                save=transfer.get_by_role('button',name='Сохранить импорт' if locale=='ru' else 'Save import',exact=True);expect(save).to_be_disabled(timeout=15000);transfer.get_by_label('Подтверждаю показанные изменения' if locale=='ru' else 'I acknowledge the reviewed changes',exact=True).check();model['generation']+=1;save.click()
                                expect(transfer.get_by_role('alert')).to_contain_text('CATALOG_CHANGED_REFRESH_REQUIRED',timeout=15000);assert next(d for d in model['foundation']['devices'] if d['id']==did)['name']=='Imported VPS'
                                transfer.get_by_role('button',name='Закрыть перенос' if locale=='ru' else 'Close transfer',exact=True).click();assert model['mutations'][before:]==['preview','save','preview']
                                print('W47_CATALOG_TRANSFER: PASS / '+locale+' / '+transport,flush=True)
                            except Exception:
                                try:
                                    page.screenshot(path=str(work/f'workspace-fail-{locale}-{transport}.png'),full_page=True)
                                    (work/f'workspace-fail-{locale}-{transport}.json').write_text(json.dumps({'url':page.url,'backup_calls':model.get('backup_calls',[]),'errors':errors,'transport':transport_errors},ensure_ascii=False),encoding='utf-8')
                                except Exception:pass
                                raise
                            finally:
                                page.goto('about:blank');origin=BASE_URL;model['secure']=False;model['local_http']=False
                        # W4.12B: native API only, no SSH profile and no connection tab.
                        model.update(secure=True,local_http=False,mode='ready',installed=True,available=False,running=True,autostart=True,polling=False,foundation=copy.deepcopy(initial),generation=7,native_management=True,native_calls=[],portable_wire=b'RFRFF-native-fixture')
                        model.pop('native_profiles',None);model.pop('native_tasks',None)
                        model.update(native_run=None,native_hold_poll=False,native_held_route=None,native_recovery=False,full_access=True)
                        model['foundation']['connections'][0].update(adapterId='rfs-api',managementConfigured=True)
                        model.update(native_tools=True,native_connection=model['foundation']['connections'][0]['id'],native_tool_calls=[],terminal_calls=[],terminal_input=bytearray(),sftp_calls=[],sftp_ops=[],sftp_requests=[],sftp_fs={'/root':{'native.txt':b'native fixture'}},proxy_requests=[],proxy_profiles=[],proxy_reject=False,software_update_job=None,software_package_job=None)
                        origin=BASE_URL
                        try:
                            page.goto(origin+'/server-hub',wait_until='domcontentloaded');pane=page.locator('.rf-server-hub-page');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                            nas=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture NAS',exact=True));nas.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click()
                            expect(nas.get_by_text('Полный доступ · Включён' if locale=='ru' else 'Full access · Enabled',exact=True)).to_be_visible()
                            shell=nas.locator('.rf-tool-shell');expect(shell).to_be_visible();expect(nas.locator('.rf-connection')).to_have_count(0)
                            expect(shell.locator('nav.rf-workspace-tabs')).to_have_count(1);expect(nas.locator('.rf-tool-card,.rf-detail-tabs')).to_have_count(0)
                            model['migration_legacy']=True
                            shell.get_by_role('button',name='Миграция' if locale=='ru' else 'Migration',exact=True).click()
                            migration=page.get_by_test_id('migration-panel')
                            expect(migration).to_be_visible()
                            expect(migration.get_by_role('alert')).to_contain_text('Migration API')
                            refresh=migration.locator('[data-refresh]')
                            refresh.click()
                            # H4C migration view is a single replacement layout, not a second card stack over the legacy page.
                            for selector in ('.operation-head','.route-diagram','.metric-grid','.summary-pair .disk-card','.summary-pair .verification-card','.dns-panel','.action-panel','.technical-details'):
                                expect(migration.locator(selector)).to_have_count(1)
                            expect(migration.locator('.summary-pair .card')).to_have_count(2)
                            expect(migration.locator('.summary-pair > .summary-column')).to_have_count(1)
                            assert migration.locator('.hero,.compact-disk,.compact-statuses').count()==0, 'legacy migration layout still mounted'
                            expect(migration.locator('[data-dns-state]')).to_have_count(1)
                            def mig_expect(state):
                                expect(migration).to_have_attribute('data-outcome',state)
                                if state!='ready':expect(migration.locator('[data-migration-action=start]')).to_have_count(0)
                                if state not in ('paused','failed'):expect(migration.locator('[data-migration-action=resume]')).to_have_count(0)
                            def mig_action(op,state):
                                model.update(mig_action=op,mig_next=state)
                                if op not in ('stop','pause'):migration.locator('input[type=password]').fill('sample-credential')
                                migration.locator('[data-migration-action='+op+']').click()
                                expect(refresh).to_be_enabled()
                                assert model['mig_state']==state, (op,model['mig_state'],state)
                                mig_expect('failed' if state in ('blocked','timeout','component') else state)
                            for width in (800,1080,1140):
                                page.set_viewport_size(dict(width=width,height=900))
                                labels=shell.locator('nav.rf-workspace-tabs .rf-tab-label')
                                assert labels.count()>0 and labels.evaluate_all('(xs)=>xs.every(x=>x.scrollWidth<=x.clientWidth+1 && x.clientHeight<=parseFloat(getComputedStyle(x).lineHeight)+2)'), 'broken tab labels'
                            for mig_width in (1280,390):
                                page.set_viewport_size(dict(width=mig_width,height=900))
                                mig_expect('idle')
                                migration.get_by_role('button',name='RFS Token',exact=True).click()
                                expect(migration.locator('[data-migration-action=check]')).to_be_disabled()
                                migration.get_by_role('button',name='SSH',exact=True).click()
                                migration.locator('input[placeholder="IP / DNS"]').fill('source.test')
                                mig_action('check','timeout')
                                expect(migration.get_by_role('alert')).to_contain_text('SSH')
                                mig_action('check','connected')
                                mig_action('prepare','blocked')
                                expect(migration.get_by_role('alert')).to_contain_text('22.04')
                                expect(migration.locator('[data-step=inventory]')).to_have_attribute('data-result','failed')
                                expect(migration.get_by_role('alert')).to_contain_text('26.04')
                                expect(migration.locator('[data-migration-action=resume]')).to_have_count(0)
                                mig_action('cancel','cancelled')
                                mig_action('check','connected')
                                mig_action('prepare','component')
                                expect(migration.get_by_role('alert')).to_contain_text('example==1.0')
                                expect(migration.get_by_role('alert')).to_contain_text('wheel')
                                mig_action('cancel','cancelled')
                                mig_action('check','connected')
                                mig_action('prepare','ready')
                                expect(migration.locator('[data-host=source]')).to_contain_text('192.0.2.1')
                                assert migration.evaluate('(el)=>el.scrollWidth<=el.clientWidth+2'), 'migration inventory overflow'
                                calls=model['native_calls'].count('migration-start')
                                model['mig_drop_reply']=True
                                mig_action('start','running')
                                assert model['native_calls'].count('migration-start')==calls+1
                                if mig_width==1280:
                                    page.screenshot(path=str(work/f'h4e-migration-active-{locale}.png'),full_page=True)
                                live=migration.get_by_test_id('sync-live')
                                expect(live.get_by_text('2.4MB/s',exact=True)).to_be_visible()
                                expect(live).to_contain_text('00:01:13')
                                expect(live).to_contain_text('32 / 51')
                                expect(live.locator('[data-workers]')).to_contain_text('4 / 4')
                                expect(migration.locator('[data-step=final]')).to_have_attribute('data-result','planned')
                                assert live.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2')
                                for mode in ('scan','verify','idle'):
                                    model['sync_mode']=mode
                                    refresh.click();expect(live.locator('progress')).to_have_count(0)
                                    expect(refresh).to_be_enabled()
                                model.pop('sync_mode')
                                model['mig_offline']=True;refresh.click();mig_expect('offline')
                                expect(migration.locator('[data-migration-action]')).to_have_count(0)
                                model['mig_offline']=False;refresh.click();mig_expect('running')
                                page.reload(wait_until='domcontentloaded')
                                expect(migration.locator('progress')).to_have_attribute('value','43')
                                assert 'sample-credential' not in page.url
                                mig_action('pause','paused')
                                page.reload(wait_until='domcontentloaded');mig_expect('paused')
                                expect(migration.locator('[data-migration-action=stop]')).to_be_enabled()
                                expect(migration.locator('[data-defer]')).to_be_checked()
                                expect(migration.locator('[data-apt]')).to_contain_text('bind9-dnsutils')
                                migration.locator('[data-speed]').select_option('single')
                                migration.locator('[data-speed]').select_option('fast')
                                mig_action('resume','running')
                                assert model['mig_speed']=='fast'
                                mig_action('stop','cancelled')
                                mig_action('check','connected')
                                mig_action('prepare','ready')
                                mig_action('start','running')
                                model['mig_state']='deferred';refresh.click();mig_expect('deferred')
                                page.reload(wait_until='domcontentloaded');mig_expect('deferred')
                                expect(migration.locator('[data-migration-action=activate]')).to_be_visible()
                                mig_action('activate','running')
                                model['mig_state']='partial';refresh.click();mig_expect('partial')
                                mig_action('retry','running')
                                model['mig_state']='success';refresh.click();mig_expect('success')
                                expect(migration.locator('.report')).to_contain_text('192.0.2.2')
                                expect(migration.locator('.metric-tile').filter(has_text='Простой при переключении' if locale=='ru' else 'Cutover downtime')).to_contain_text('00:00:17')
                                expect(migration.locator('.migration-overview')).not_to_contain_text('Расчётный пик' if locale=='ru' else 'Estimated peak')
                                expect(migration.locator('.technical-details')).to_contain_text('Расчётный пик' if locale=='ru' else 'Estimated peak')
                                page.set_viewport_size({'width':1920,'height':1080})
                                page.screenshot(path=str(work/f'h4e-migration-complete-{locale}.png'),full_page=True)
                                # Capture the actual new migration report, not another workspace tab.
                                for shot_width,shot_height,shot_name in ((1920,1080,'1920x1080'),(2560,1440,'2560x1440'),(1366,768,'1366x768'),(390,844,'mobile')):
                                    page.set_viewport_size({'width':shot_width,'height':shot_height})
                                    assert migration.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'migration horizontal overflow '+shot_name
                                    page.screenshot(path=str(work/f'h4c-migration-after-{shot_name}-{locale}.png'),full_page=True)
                                page.reload(wait_until='domcontentloaded');mig_expect('success')
                                expect(migration.locator('[data-testid="migration-compact-summary"]')).to_contain_text('Миграция завершена' if locale=='ru' else 'Migration complete')
                                expect(migration.locator('.hero')).to_have_count(0)
                                # H4F: explicit manual acceptance closes the
                                # slot and exposes the durable report history.
                                expect(migration.locator('[data-migration-action=finalize]')).to_be_visible()
                                migration.locator('[data-migration-action=finalize]').click()
                                dialog=migration.get_by_test_id('migration-finalize-dialog');expect(dialog).to_be_visible()
                                if mig_width==1280:page.screenshot(path=str(work/f'h4g-migration-finalize-{locale}.png'),full_page=True)
                                dialog.get_by_label('Приложения и сервисы проверены вручную' if locale=='ru' else 'Applications and services checked manually',exact=True).check()
                                dialog.get_by_label('SSH назначения проверен вручную' if locale=='ru' else 'Destination SSH checked manually',exact=True).check()
                                dialog.locator('select').first.select_option('deferred')
                                dialog.get_by_role('button',name='Подтвердить и закрыть' if locale=='ru' else 'Confirm and close',exact=True).click()
                                expect(migration.get_by_test_id('migration-history')).to_be_visible(timeout=15000)
                                expect(migration.get_by_test_id('migration-history')).to_contain_text('Source VPS')
                                expect(migration.get_by_test_id('migration-history')).to_contain_text('00:00:42')
                                expect(migration.get_by_test_id('migration-history')).to_contain_text('00:00:58')
                                migration.get_by_test_id('migration-report').click()
                                expect(migration.locator('.technical-block')).to_contain_text('fixture final migration report')
                                page.screenshot(path=str(work/f'h4f-migration-history-{locale}.png'),full_page=True)
                                migration.get_by_test_id('new-migration').click()
                                expect(migration.locator('[data-migration-action=check]')).to_be_visible()
                                expect(migration.get_by_test_id('migration-history')).to_have_count(0)
                                expect(migration.get_by_test_id('new-migration-panel')).to_be_visible()
                                expect(migration.locator('[data-testid="migration-disk-summary"]')).to_have_count(0)
                                migration.locator('input[placeholder="IP / DNS"]').fill('new-source.test')
                                migration.locator('input[type=password]').fill('new-secret')
                                if mig_width==1280:
                                    page.wait_for_timeout(4500)
                                    expect(migration.get_by_test_id('new-migration-panel')).to_be_visible()
                                    expect(migration.locator('input[placeholder="IP / DNS"]')).to_have_value('new-source.test')
                                    expect(migration.locator('input[type=password]')).to_have_value('new-secret')
                                    expect(migration.get_by_test_id('migration-history')).to_have_count(0)
                                 if mig_width==1280 and locale=='ru':
                                     # H4H: polling is deliberately slow and temporarily fails while
                                     # the user is editing the new-migration form.  The form must keep
                                     # its enabled state, layout, values and focus for a full minute.
                                     host_field=migration.locator('input[placeholder="IP / DNS"]')
                                     speed_field=migration.locator('[data-speed]')
                                     host_field.focus();expect(host_field).to_be_focused()
                                     page.wait_for_timeout(4500)
                                     expect(host_field).to_be_focused()
                                     expect(host_field).to_have_value('new-source.test')
                                     speed_field.focus();page.keyboard.press('Alt+ArrowDown');expect(speed_field).to_be_focused()
                                     model['mig_status_delay']=0.35;model['mig_status_failures']=2
                                     before_controls=page.evaluate("""() => {
                                       const root=document.querySelector('[data-testid="migration-panel"]');
                                       return ['input[placeholder="IP / DNS"]','input[type="password"]','select[data-destination]','select[data-speed]'].map(selector=>{
                                         const el=root.querySelector(selector);const rect=el.getBoundingClientRect();
                                         return {selector,disabled:!!el.disabled,opacity:getComputedStyle(el).opacity,
                                           rect:[rect.x,rect.y,rect.width,rect.height]};
                                       });
                                     }""")
                                     page.wait_for_timeout(61000)
                                     after_controls=page.evaluate("""() => {
                                       const root=document.querySelector('[data-testid="migration-panel"]');
                                       return ['input[placeholder="IP / DNS"]','input[type="password"]','select[data-destination]','select[data-speed]'].map(selector=>{
                                         const el=root.querySelector(selector);const rect=el.getBoundingClientRect();
                                         return {selector,disabled:!!el.disabled,opacity:getComputedStyle(el).opacity,
                                           rect:[rect.x,rect.y,rect.width,rect.height]};
                                       });
                                     }""")
                                     assert before_controls==after_controls,(before_controls,after_controls)
                                     expect(speed_field).to_be_focused()
                                     expect(host_field).to_have_value('new-source.test')
                                     expect(migration.locator('input[type=password]')).to_have_value('new-secret')
                                     expect(migration.get_by_test_id('migration-history')).to_have_count(0)
                                     assert migration.locator('[role=alert]').count()==0,'transient polling error changed the form'
                                     model.pop('mig_status_delay',None);model.pop('mig_status_failures',None)
                                     print('H4H-MIGRATION-POLLING: PASS / RU / 60s / slow+temporary-failure',flush=True)
                                page.screenshot(path=str(work/f'h4f-migration-new-{locale}.png'),full_page=True)
                                migration.get_by_test_id('cancel-new-migration').click()
                                expect(migration.get_by_test_id('migration-history')).to_be_visible()
                                print(f'MIG-UI lifecycle PASS locale={locale} width={mig_width}',flush=True)
                                model['mig_state']='idle';page.reload(wait_until='domcontentloaded');mig_expect('idle')
                            page.set_viewport_size(dict(width=1280,height=900))
                            model.update(unified_fixture=True,unified_actions=[])
                            try:
                                shell.get_by_role('button',name='Подключения' if locale=='ru' else 'Connections',exact=True).click()
                                for token,scope in [('R'*43,'monitor'),('U'*43,'universal')]:
                                    nas.get_by_role('button',name='Настроить токен' if locale=='ru' else 'Configure token',exact=True).click()
                                    dialog=pane.get_by_role('dialog');expect(dialog).to_be_visible()
                                    dialog.locator('input[type=password]').fill(token)
                                    with page.expect_response(lambda response: response.url.endswith('/api/modules/server-manager/rfs-credential') and response.request.method=='POST',timeout=10000) as token_response:
                                        dialog.get_by_role('button',name='Сохранить токен' if locale=='ru' else 'Save token',exact=True).click()
                                    response=token_response.value
                                    assert response.status==200,('unified credential HTTP',response.status,scope)
                                    assert response.json()=={'ok':True},'unified credential response contract'
                                    expect(dialog).to_have_count(0,timeout=10000)
                                    if scope=='universal':
                                        expect(nas.get_by_text('Универсальный токен · мониторинг и управление' if locale=='ru' else 'Universal token · monitoring and management',exact=True)).to_be_visible()
                                        expect(nas.get_by_text('Дополнительные настройки старых RFS' if locale=='ru' else 'Legacy RFS settings',exact=True)).to_have_count(0)
                                assert model['unified_actions']==['monitor','universal'],model['unified_actions']
                                print('W49D_UNIFIED_TOKEN_UI: PASS / '+locale,flush=True)
                            finally:model.pop('unified_fixture',None)
                            shell.get_by_role('button',name='Обзор' if locale=='ru' else 'Overview',exact=True).click()
                            shell.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click()
                            backup=nas.locator('.rf-remote-backup');expect(backup).to_be_visible();expect(nas.get_by_text('Управление через RFS API' if locale=='ru' else 'Managed via RFS API',exact=True)).to_be_visible()
                            backup.locator('nav.rb-tabs').get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click();expect(backup.get_by_text('native-rff · '+('Локальное' if locale=='ru' else 'Local'),exact=True)).to_be_visible(timeout=20000)
                            backup.locator('nav.rb-tabs').get_by_role('button',name='Архивы RFF' if locale=='ru' else 'RFF archives',exact=True).click();expect(backup.get_by_text('e'*32,exact=True)).to_be_visible(timeout=20000)
                            with page.expect_download(timeout=30000) as event:
                                backup.get_by_role('button',name='Скачать на компьютер' if locale=='ru' else 'Download to computer',exact=True).click()
                            assert Path(event.value.path()).read_bytes()==model['portable_wire']
                            backup.get_by_role('button',name='Импортировать RFF' if locale=='ru' else 'Import RFF',exact=True).click();form=backup.locator('form.rb-form');form.locator('input[type=file]').set_input_files({'name':'portable.rff','mimeType':'application/octet-stream','buffer':model['portable_wire']});form.get_by_role('button',name='Продолжить' if locale=='ru' else 'Continue',exact=True).click()
                            expect(backup.get_by_text('Архив импортирован' if locale=='ru' else 'Archive imported',exact=True)).to_be_visible(timeout=30000)
                            assert {'capabilities','profiles','portable-list','download','import'}<=set(model['native_calls']),model['native_calls']
                            print('W412B_NATIVE_API_UI: PASS / '+locale,flush=True)
                            # Recovery is visible even on an older RFS. Update detection, start,
                            # real progress, reload and completion all use the same background RPC.
                            assert model['native_recovery'] is False
                            backup.locator('nav.rb-tabs').get_by_role('button',name='Восстановление' if locale=='ru' else 'Recovery',exact=True).click()
                            unavailable=backup.get_by_test_id('recovery-update-required');expect(unavailable).to_be_visible(timeout=20000)
                            card=backup.get_by_test_id('recovery-archive');expect(card).to_have_count(1,timeout=20000)
                            prepare=card.get_by_role('button')
                            expect(prepare).to_be_disabled();assert 'recovery-stage-start' not in model['native_calls']
                            model['native_recovery']=True;model.update(native_deploy=True,native_deploy_run=None)
                            unavailable.get_by_role('button',name='Проверить после обновления' if locale=='ru' else 'Check after update',exact=True).click()
                            expect(unavailable).to_have_count(0,timeout=20000);expect(prepare).to_be_enabled(timeout=20000)
                            expect(prepare).to_have_text('Восстановить' if locale=='ru' else 'Restore')
                            prepare.click()
                            active=backup.get_by_test_id('backup-active-run');expect(active).to_be_visible(timeout=20000)
                            expect(active.get_by_text('Извлечение файлов' if locale=='ru' else 'Extracting files',exact=True).first).to_be_visible(timeout=20000)
                            model['native_run']['progress'].update(detail_steps=True,step='recovery-check-files',files_done=25,total_files=100,phase_seconds=10)
                            expect(active.get_by_test_id('rff-estimate')).to_contain_text('00:30',timeout=20000)
                            expect(active).to_contain_text('25 / 100')
                            model['native_run']['progress'].update(files_done=100)
                            expect(active).to_contain_text('99.9%',timeout=20000)
                            model['native_run']['progress'].update(step='recovery-finish')
                            expect(active.locator('[aria-current=step]')).to_contain_text('Подготовка баз данных' if locale=='ru' else 'Preparing databases',timeout=20000)
                            assert model['native_calls'].count('recovery-stage-start')==1
                            page.reload(wait_until='domcontentloaded');expect(backup).to_be_visible(timeout=20000)
                            expect(active).to_be_visible(timeout=20000)
                            model['native_run'].update(state='success',finished=ago(),result_target='/var/lib/routerforge-server/backup-engine/restores/rff-recovery-fixture/root',recovery={'archive':'e'*32,'source_os':{'ID':'ubuntu','VERSION_ID':'24.04'},'target_os':{'ID':'ubuntu','VERSION_ID':'26.04'},'source_host':'fixture-source','entries':100,'logical_bytes':1024,'database_dumps':0,'archive_sha256':'a'*64,'os_compatible':False,'stage':'/var/lib/routerforge-server/backup-engine/restores/rff-recovery-fixture/root','live_apply':False})
                            auto=backup.get_by_test_id('deployment-dialog')
                            expect(auto).to_be_visible(timeout=20000)
                            assert 'recovery-deploy-start' not in model['native_calls']
                            auto.get_by_role('button',name='Отмена' if locale=='ru' else 'Cancel',exact=True).click()
                            expect(auto).to_have_count(0)
                            expect(backup.locator('nav.rb-tabs').get_by_role('button',name='Восстановление' if locale=='ru' else 'Recovery',exact=True)).to_have_attribute('aria-pressed','true')
                            result=backup.get_by_test_id('recovery-result');result.locator(':scope > summary').click();expect(result.get_by_text('ubuntu 24.04',exact=True)).to_be_visible(timeout=20000)
                            expect(result.get_by_text('ubuntu 26.04',exact=True)).to_be_visible()
                            expect(result.get_by_text('Совместимость платформы не подтверждена. Проверь ОС и архитектуру.' if locale=='ru' else 'Platform compatibility unconfirmed. Check OS and architecture.',exact=True)).to_be_visible()
                            expect(backup.get_by_role('button',name='Восстановить сервер' if locale=='ru' else 'Restore server',exact=True)).to_have_count(0)
                            expect(prepare).to_be_enabled()
                            expect(active).to_have_count(0,timeout=20000)
                            assert model['native_calls'].count('recovery-stage-start')==1
                            page.screenshot(path=str(work/f'recovery-stage-{locale}.png'),full_page=True)
                            print('W49D_WEB_RECOVERY_STAGE: PASS / '+locale,flush=True)
                            staged=backup.get_by_test_id('recovery-deployment')
                            staged.locator('details > summary').first.click()
                            staged.get_by_role('button',name='Освободить место на VPS' if locale=='ru' else 'Free space on VPS',exact=True).click()
                            expect(staged.get_by_role('button',name='Удалить распаковку' if locale=='ru' else 'Remove extracted files',exact=True)).to_be_visible()
                            staged.get_by_role('button',name='Отмена' if locale=='ru' else 'Cancel',exact=True).click()
                            assert 'recovery-cleanup-start' not in model['native_calls']
                            staged.locator('details > summary').first.click()
                            model['hold_plan']=True
                            expect(prepare).to_be_enabled(timeout=20000);prepare.click()
                            expect(backup.get_by_test_id('restore-wait')).to_be_visible(timeout=3000)
                            for _ in range(100):
                                if model.get('held_plan'):break
                                page.wait_for_timeout(50)
                            plan_route,plan=model.pop('held_plan')
                            plan_route.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':True,'result':plan}))
                            dlg=backup.get_by_test_id('deployment-dialog');expect(dlg).to_be_visible(timeout=20000)
                            groups=dlg.get_by_test_id('deployment-group');expect(groups).to_have_count(8)
                            for group in groups.all():
                                header=group.locator(':scope > summary')
                                expect(header).to_have_count(1)
                                if group.get_attribute('open') is None:header.click()
                                expect(group).to_have_js_property('open',True)
                            def deploy_checkbox(name):return dlg.locator('label[data-testid=deployment-item]').filter(has=page.get_by_text(name,exact=True)).locator('input[type=checkbox]')
                            expect(deploy_checkbox('db-permissions')).not_to_be_checked();expect(deploy_checkbox('vendor.list')).to_be_disabled();expect(deploy_checkbox('/srv/app')).to_be_checked();expect(deploy_checkbox('app')).to_be_checked();expect(deploy_checkbox('/opt/conflict')).to_be_disabled()
                            expect(deploy_checkbox('/var/www/html')).to_be_checked();expect(deploy_checkbox('standalone')).not_to_be_checked();expect(dlg.get_by_text('Сеть будет воссоздана как bridge' if locale=='ru' else 'Network will be reconstructed as a bridge',exact=False)).to_be_visible();deploy_checkbox('standalone').check();expect(deploy_checkbox('standalone')).to_be_checked();expect(deploy_checkbox('/etc/letsencrypt')).to_be_checked();expect(deploy_checkbox('/etc/cron.d/app')).not_to_be_checked()
                            expect(dlg.get_by_text('Собрать и загрузить AmneziaWG' if locale=='ru' else 'Build and load AmneziaWG',exact=False).first).to_be_visible()
                            expect(deploy_checkbox('/etc/systemd/system/app.timer')).not_to_be_checked()
                            network_notice='В копии нет параметров моста' if locale=='ru' else 'Bridge options are missing'
                            stats_notice='Текущую статистику AntiScan' if locale=='ru' else 'current AntiScan statistics'
                            expect(dlg.get_by_test_id('recovery-change-notice')).to_have_count(1)
                            expect(dlg.get_by_test_id('recovery-change-notice')).to_contain_text(network_notice)
                            expect(dlg.get_by_test_id('recovery-change-notice')).to_contain_text('NET_ADMIN')
                            expect(dlg.get_by_test_id('deployment-item').filter(has_text=stats_notice)).to_be_visible()
                            expect(dlg.get_by_text('Восстановить и включить таймер' if locale=='ru' else 'Restore and enable timer',exact=False)).to_be_visible()
                            deploy_checkbox('/etc/cron.d/app').check();expect(deploy_checkbox('/etc/cron.d/app')).to_be_checked()
                            mode=dlg.get_by_role('combobox',name='Режим восстановления' if locale=='ru' else 'Recovery mode',exact=True);expect(mode).to_have_value('selective');mode.select_option('environment');expect(deploy_checkbox('standalone')).not_to_be_checked();expect(deploy_checkbox('/etc/cron.d/app')).not_to_be_checked()
                            expect(dlg.get_by_text('jq',exact=True)).to_be_visible();expect(dlg.get_by_text('application',exact=True)).to_be_visible();expect(dlg.get_by_text('app.service',exact=True)).to_be_visible()
                            mode.select_option('all');expect(mode).to_have_value('all');expect(dlg.get_by_test_id('deploy-skipped')).to_be_visible();expect(dlg.get_by_test_id('deploy-start')).to_be_disabled();expect(deploy_checkbox('standalone')).to_be_checked();expect(deploy_checkbox('vendor.list')).not_to_be_checked()
                            expect(dlg.get_by_test_id('recovery-change-notice')).to_have_count(2)
                            expect(dlg.get_by_test_id('recovery-change-notice').filter(has_text=stats_notice)).to_be_visible()
                            mode.select_option('environment')
                            mode.select_option('selective');expect(deploy_checkbox('/srv/app')).not_to_be_checked();deploy_checkbox('app').check();expect(deploy_checkbox('/srv/app')).to_be_checked()
                            dlg.get_by_test_id('deploy-start').click();expect(active).to_be_visible(timeout=20000)
                            expect(active.get_by_text('Восстановление данных' if locale=='ru' else 'Restoring data',exact=True).first).to_be_visible(timeout=20000)
                            expect(backup.get_by_test_id('restore-overlay')).to_be_visible()
                            backup.get_by_test_id('restore-dismiss').click()
                            backup.get_by_role('button',name='Ход восстановления' if locale=='ru' else 'Recovery progress',exact=True).click()
                            page.reload(wait_until='domcontentloaded');expect(active).to_be_visible(timeout=20000)
                            model['native_deploy_run'].update(state='success',finished=ago(),deployment={'stage':'7'*32,'mode':'portable-applications','whole_system':False,'items':[{'id':'1'*24,'kind':'data','name':'/srv/app','state':'success'},{'id':'2'*24,'kind':'compose','name':'app','state':'success','running':1,'volumes':1}],'not_migrated':['systemd: custom.service'],'not_migrated_count':1,'selected_items_verified':2,'service_health':dict(monitored=3,source=['old.service'],before=[],current=['old.service','new.service']),'matching_content':['/etc/same'],'unavailable':[dict(name='/root/existing',reason='TARGET_EXISTS'),dict(name='extra',reason='DEPLOY_CONTAINER_HOST_OPTION_UNSUPPORTED',host_option='Privileged, SecurityOpt')],'unavailable_count':2})
                            expect(backup.get_by_test_id('restore-finished')).to_be_visible(timeout=20000)
                            expect(backup.get_by_test_id('restore-finished')).to_contain_text('Готово с предупреждениями' if locale=='ru' else 'Completed with warnings')
                            expect(backup.get_by_test_id('recovery-warnings')).to_contain_text('custom.service')
                            expect(backup.get_by_test_id('recovery-warnings')).to_contain_text('Privileged, SecurityOpt')
                            expect(backup.get_by_test_id('recovery-warnings')).not_to_contain_text('/root/existing')
                            notices=backup.get_by_test_id('recovery-warnings')
                            expect(notices).to_contain_text('old.service · '+('Сбой был и на исходном сервере' if locale=='ru' else 'Also failed on the source server'))
                            expect(notices).to_contain_text('new.service · '+('Сбой появился за время операции' if locale=='ru' else 'Failure observed during this run'))
                            identical=backup.get_by_test_id('matching-targets')
                            expect(identical).to_have_js_property('open',False)
                            identical.locator('summary').click()
                            expect(identical.get_by_text('/etc/same',exact=True)).to_be_visible()
                            expect(notices).not_to_contain_text('/etc/same')
                            existing=backup.get_by_test_id('existing-targets')
                            expect(existing).to_have_js_property('open',False)
                            existing.locator('summary').click()
                            expect(existing.get_by_text('/root/existing',exact=True)).to_be_visible()
                            backup.get_by_test_id('restore-dismiss').click()
                            expect(backup.get_by_test_id('restore-overlay')).to_have_count(0)
                            expect(active).to_have_count(0,timeout=20000);expect(backup.get_by_test_id('deployment-result')).to_be_visible(timeout=20000)
                            assert model['native_calls'].count('recovery-deploy-start')==1 and model['native_calls'].count('recovery-stage-start')==1
                            expect(backup.get_by_test_id('deployment-result')).to_contain_text('Перенесено по истории этой копии: 2' if locale=='ru' else 'Migrated in this recovery history: 2')
                            print('W414_PREPARED_DEPLOYMENT: PASS / '+locale,flush=True)
                            model.pop('native_deploy',None);model.pop('native_deploy_run',None)
                            model['native_run']=None
                            backup.locator('nav.rb-tabs').get_by_role('button',name='Архивы RFF' if locale=='ru' else 'RFF archives',exact=True).click()

                            # A real pending status request must not lock navigation or other native tools.
                            model['native_run']={'id':'8'*32,'state':'running','operation':'backup','profile':'native-rff','task':{'id':'FULL','format':'rff'},'created':ago(),'progress':{'message_type':'rff_progress','phase':'pack','phases':['prepare','scan','pack','verify','publish','rotate'],'phase_seconds':12,'run_seconds':18,'entries':320,'archive_bytes':1024}}
                            backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                            active=backup.get_by_test_id('backup-active-run');expect(active).to_be_visible(timeout=20000)
                            expect(backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True)).to_be_enabled(timeout=20000)
                            model['native_hold_poll']=True
                            for _ in range(100):
                                if model['native_held_route']:break
                                page.wait_for_timeout(100)
                            assert model['native_held_route'],'BACKGROUND_POLL_NOT_HELD'
                            tabs=backup.locator('nav.rb-tabs')
                            tabs.get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click(timeout=1500)
                            expect(backup.get_by_text('native-rff · '+('Локальное' if locale=='ru' else 'Local'),exact=True)).to_be_visible(timeout=1500)
                            tabs.get_by_role('button',name='Задания' if locale=='ru' else 'Tasks',exact=True).click(timeout=1500)
                            expect(active.get_by_role('button',name='Остановить операцию' if locale=='ru' else 'Stop operation',exact=True)).to_be_enabled(timeout=1500)
                            assert model['native_run']['state']=='running'
                            # All tools use the same saved API connection, without SSH credentials.
                            shell.get_by_role('button',name='Открыть терминал' if locale=='ru' else 'Open terminal',exact=True).click()
                            terminal=nas.locator('.rf-remote-terminal');expect(terminal.locator('.terminal-head [role=status]')).to_have_text('● Подключено' if locale=='ru' else '● Connected',timeout=20000)
                            expect(terminal.locator('.terminal-head strong')).to_contain_text('RFS API');terminal.locator('.terminal-canvas').click();page.keyboard.type('pwd');page.keyboard.press('Enter')
                            shell.get_by_role('button',name='Открыть файлы' if locale=='ru' else 'Open files',exact=True).click()
                            files=nas.locator('.rf-remote-files');expect(files.locator('.files-head [role=status]')).to_have_text('● Подключено' if locale=='ru' else '● Connected',timeout=20000)
                            expect(files.locator('button.files-row .entry-name').filter(has_text=re.compile(r'(?:^|\s)native\.txt$'))).to_be_visible(timeout=20000)
                            shell.get_by_role('button',name='Reverse Proxy Manager',exact=True).click();proxy_panel=nas.locator('.rf-remote-proxy');expect(proxy_panel).to_be_visible();expect(proxy_panel.get_by_role('button',name='Новый профиль' if locale=='ru' else 'New profile',exact=True)).to_be_enabled(timeout=20000)
                            shell.get_by_role('button',name='Software Manager',exact=True).click();software=nas.locator('.rf-tool-pane[data-pane=software]');expect(software.get_by_text('Nginx',exact=True).first).to_be_visible(timeout=20000)
                            assert set(model['native_tool_calls'])=={'terminal','sftp','proxy'},model['native_tool_calls']
                            assert len(model['terminal_calls'])==1 and len(model['sftp_calls'])==1
                            assert {'list','software-inventory'}<=set(x['op'] for x in model['proxy_requests'])
                            print('W412_NATIVE_ALL_TOOLS_NO_SSH: PASS / '+locale,flush=True)
                            assert model['native_run']['state']=='running'
                            shell.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click()
                            backup=nas.locator('.rf-remote-backup');active=backup.get_by_test_id('backup-active-run')
                            stop=active.get_by_role('button',name='Остановить операцию' if locale=='ru' else 'Stop operation',exact=True)
                            expect(stop).to_be_enabled(timeout=20000);stop.click()
                            dialog=backup.get_by_role('dialog');expect(dialog).to_be_visible()
                            dialog.get_by_role('button',name='Продолжить выполнение' if locale=='ru' else 'Keep running',exact=True).click()
                            assert 'cancel' not in model['native_calls']
                            stop.click();dialog.get_by_role('button',name='Остановить' if locale=='ru' else 'Stop',exact=True).click()
                            expect(backup.get_by_text('Операция остановлена.' if locale=='ru' else 'Operation stopped.',exact=True)).to_be_visible(timeout=20000)
                            expect(active).to_have_count(0);assert model['native_calls'].count('cancel')==1
                            held,old=model['native_held_route']
                            try:held.fulfill(status=200,content_type='application/json',body=json.dumps({'ok':True,'result':old}))
                            except Exception:pass # AbortController may already have cancelled the obsolete request.
                            page.wait_for_timeout(300);expect(active).to_have_count(0)
                            tabs=backup.locator('nav.rb-tabs');tabs.get_by_role('button',name='Операции' if locale=='ru' else 'Operations',exact=True).click()
                            expect(backup.get_by_text('Отменено' if locale=='ru' else 'Cancelled',exact=True).first).to_be_visible(timeout=20000)
                            print('W413_BACKGROUND_POLL_AND_STOP: PASS / '+locale,flush=True)
                            # Unified navigation: overview and tools are mutually exclusive. F5 retains the selected server and backup subtab.
                            nav=nas.locator('nav.rf-workspace-tabs');expect(nav).to_have_count(1)
                            # Compact desktop shell and icon tabs; same navigation/ARIA contract.
                            page.set_viewport_size({'width':1920,'height':1080})
                            expect(nav.locator('button:not(.rf-workspace-expand) svg.rf-tab-icon')).to_have_count(10)
                            expect(pane.locator('.rf-catalog-ready')).to_be_hidden()
                            expect(pane.locator('.rf-service>.rf-server-top')).to_be_hidden()
                            assert nas.evaluate("e=>{const p=e.closest('.rf-server-hub-page');return e.getBoundingClientRect().width>=p.clientWidth-48;}"), 'detail does not use available width'
                            assert nas.evaluate("e=>e.getBoundingClientRect().top-e.closest('.rf-server-hub-page').getBoundingClientRect().top<85"), 'excessive detail header'
                            expect(nas.locator('.rf-device-head .rf-head-actions')).to_be_visible()
                            expect(pane.locator('.rf-dashboard-head .rf-head-actions')).to_have_count(0)
                            assert nav.evaluate("e=>e.getBoundingClientRect().bottom-e.closest('.rf-server-hub-page').getBoundingClientRect().top<185"), 'tabs too far below module start'
                            settings_button=nas.locator('.rf-device-head .rf-head-actions').get_by_role('button',name='Настройки' if locale=='ru' else 'Settings',exact=True)
                            settings_button.click();expect(pane.locator('.rf-service>.rf-server-top')).to_be_visible();settings_button.click();expect(pane.locator('.rf-service>.rf-server-top')).to_be_hidden()
                            for shot_width,shot_height,shot_name in ((1920,1080,'1920x1080'),(2560,1440,'2560x1440'),(1366,768,'1366x768'),(390,844,'mobile')):
                                page.set_viewport_size({'width':shot_width,'height':shot_height});assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'H4C horizontal overflow '+shot_name
                                page.screenshot(path=str(work/f'h4c-after-{shot_name}-{locale}.png'),full_page=True)
                            page.set_viewport_size({'width':1280,'height':900});assert nav.evaluate('(e)=>e.scrollWidth<=e.clientWidth+2'), 'icon tab overflow'
                            page.set_viewport_size({'width':1280,'height':900})
                            nav.get_by_role('button',name='Обзор' if locale=='ru' else 'Overview',exact=True).click();expect(backup).to_be_hidden();expect(nas.locator('.rf-tool-pane:visible')).to_have_count(0)
                            nav.get_by_role('button',name='Резервное копирование' if locale=='ru' else 'Backup Center',exact=True).click();expect(backup).to_be_visible();expect(nas.locator('.rf-metrics')).to_have_count(0)
                            query=urllib.parse.parse_qs(urllib.parse.urlsplit(page.url).query);assert query.get('section')==['backup'] and query.get('backupSection')==['runs'] and query.get('server'),query
                            page.reload(wait_until='domcontentloaded');expect(backup).to_be_visible(timeout=20000);expect(backup.locator('nav.rb-tabs').get_by_role('button',name='Операции' if locale=='ru' else 'Operations',exact=True)).to_have_attribute('aria-pressed','true');expect(backup.get_by_text('Отменено' if locale=='ru' else 'Cancelled',exact=True).first).to_be_visible(timeout=20000)
                            print('W413_UNIFIED_NAV_RELOAD: PASS / '+locale,flush=True)
                            # Full lifecycle through the same existing management connection.
                            model['native_profiles']=[{'id':'native-rff','backend':'local','repository':'/srv/rff','format':'rff'},{'id':'DSNAS','backend':'sftp','repository':'sftp:rfs-fixture:/Backups/DS1','format':'rff','mount':None,'sftp':{'host':'nas.example','port':22022,'username':'fixture-user','auth':'password','fingerprint':'SHA256:'+'A'*43}}]
                            model['native_tasks']=[{'id':'FULL','profile':'DSNAS','mode':'full','format':'rff','schedule':'daily','retention':{'last':7}}]
                            backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                            tabs=backup.locator('nav.rb-tabs');tabs.get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click()
                            storage=backup.locator('.rb-panel').filter(has=page.get_by_text('DSNAS · SFTP',exact=True));expect(storage).to_be_visible(timeout=20000)
                            # Older RFS: show disabled actions with one actionable explanation. Do not send unsupported RPCs.
                            model['native_lifecycle']=False
                            lifecycle_calls_before=len(model['native_calls'])
                            backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                            unavailable=backup.get_by_test_id('backup-lifecycle-unavailable');expect(unavailable).to_be_visible(timeout=20000)
                            expect(unavailable.locator('code')).to_have_text('rfs self-update')
                            for ru,en in [('Настроить','Configure'),('Проверить подключение','Check connection'),('Приостановить','Pause'),('Отключить','Disconnect')]:
                                action=storage.get_by_role('button',name=ru if locale=='ru' else en,exact=True);expect(action).to_be_visible();expect(action).to_be_disabled()
                            expect(storage.get_by_role('button',name='Архивы' if locale=='ru' else 'Archives',exact=True)).to_be_enabled(timeout=20000)
                            tabs.get_by_role('button',name='Задания' if locale=='ru' else 'Tasks',exact=True).click()
                            task=backup.locator('.rb-panel').filter(has=page.get_by_text('FULL',exact=True))
                            for ru,en in [('Приостановить','Pause'),('Удалить задание','Delete task')]:
                                action=task.get_by_role('button',name=ru if locale=='ru' else en,exact=True);expect(action).to_be_visible();expect(action).to_be_disabled()
                            expect(task.get_by_role('button',name='Создать копию' if locale=='ru' else 'Create backup',exact=True)).to_be_enabled(timeout=20000)
                            tabs.get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click()
                            assert not {'profile-update','profile-check','profile-enable','profile-remove','task-enable','task-delete'} & set(model['native_calls'][lifecycle_calls_before:])
                            model['native_lifecycle']=True
                            unavailable.get_by_role('button',name='Проверить после обновления' if locale=='ru' else 'Check after update',exact=True).click()
                            expect(unavailable).to_have_count(0,timeout=20000)
                            expect(storage.get_by_role('button',name='Настроить' if locale=='ru' else 'Configure',exact=True)).to_be_enabled(timeout=20000)
                            print('W413_FEATURE_AVAILABILITY: PASS / '+locale,flush=True)
                            storage.get_by_role('button',name='Настроить' if locale=='ru' else 'Configure',exact=True).click();dlg=backup.get_by_role('dialog');expect(dlg).to_be_visible();dlg.get_by_label('Имя хранилища' if locale=='ru' else 'Storage name',exact=True).fill('DSNAS renamed');dlg.locator('input[name=repository]').fill('/Backups/New/DS1/');dlg.get_by_role('button',name='Сохранить изменения' if locale=='ru' else 'Save changes',exact=True).click()
                            storage=backup.locator('.rb-panel').filter(has=page.get_by_text('DSNAS renamed · SFTP',exact=True));expect(storage).to_be_visible(timeout=20000);assert model['native_tasks'][0]['profile']=='DSNAS'
                            storage.get_by_role('button',name='Проверить подключение' if locale=='ru' else 'Check connection',exact=True).click();backup.get_by_role('dialog').get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click();expect(backup.get_by_text('Подключение и запись проверены' if locale=='ru' else 'Connection and write access verified',exact=True)).to_be_visible(timeout=20000)
                            storage.get_by_role('button',name='Приостановить' if locale=='ru' else 'Pause',exact=True).click();backup.get_by_role('dialog').get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click();expect(storage.get_by_text('Приостановлено' if locale=='ru' else 'Paused',exact=True)).to_be_visible()
                            tabs.get_by_role('button',name='Задания' if locale=='ru' else 'Tasks',exact=True).click();task=backup.locator('.rb-panel').filter(has=page.get_by_text('FULL',exact=True));expect(task.get_by_role('button',name='Создать копию' if locale=='ru' else 'Create backup',exact=True)).to_be_disabled()
                            task.get_by_role('button',name='Приостановить' if locale=='ru' else 'Pause',exact=True).click();backup.get_by_role('dialog').get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click();expect(task.get_by_text('Приостановлено' if locale=='ru' else 'Paused',exact=True)).to_be_visible()
                            task.get_by_role('button',name='Удалить задание' if locale=='ru' else 'Delete task',exact=True).click();backup.get_by_role('dialog').get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click();expect(task).to_have_count(0)
                            tabs.get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click();expect(storage.get_by_role('button',name='Отключить' if locale=='ru' else 'Disconnect',exact=True)).to_be_enabled();storage.get_by_role('button',name='Отключить' if locale=='ru' else 'Disconnect',exact=True).click();backup.get_by_role('dialog').get_by_role('button',name='Подтвердить' if locale=='ru' else 'Confirm',exact=True).click();expect(storage).to_have_count(0)
                            assert {'profile-update','profile-check','profile-enable','task-enable','task-delete','profile-remove'}<=set(model['native_calls'])
                            print('W413_BACKUP_LIFECYCLE: PASS / '+locale,flush=True)
                            # Common profiles: existing source -> router vault -> new server; no secret fields.
                            model.update(native_shared=True,common_profiles=[],common_fixture={'id':'common-fixture','source':'source-fixture','sourceName':'Source VPS','profile':'DSNAS','label':'DSNAS','path':'/Backups/DS1'},native_restic=False,native_profiles=[{'id':'native-rff','backend':'local','repository':'/srv/rff','format':'rff'}],native_run=None)
                            backup.locator(':scope > header.rb-head').get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True).click()
                            backup.locator('nav.rb-tabs').get_by_role('button',name='Хранилища' if locale=='ru' else 'Storage',exact=True).click()
                            choose=backup.get_by_test_id('shared-storage-open');expect(choose).to_be_enabled(timeout=20000);choose.click()
                            dlg=backup.get_by_test_id('shared-storage-dialog');expect(dlg).to_be_visible(timeout=20000)
                            dlg.get_by_role('combobox',name='Импорт с подключённого сервера' if locale=='ru' else 'Import from connected server',exact=True).select_option('source-fixture')
                            dlg.get_by_role('button',name='Использовать DSNAS' if locale=='ru' else 'Use DSNAS',exact=True).click();expect(dlg.get_by_label('Каталог на NAS' if locale=='ru' else 'NAS directory',exact=True)).to_have_value('/Backups/DS1',timeout=20000)
                            expect(dlg.locator('input[type=password]')).to_have_count(0)
                            dlg.get_by_label('Имя профиля на этом сервере' if locale=='ru' else 'Profile ID on this server',exact=True).fill('ImportedNAS');dlg.get_by_test_id('shared-storage-connect').click();expect(dlg).to_have_count(0,timeout=20000)
                            expect(backup.get_by_text('ImportedNAS · SFTP',exact=True)).to_be_visible(timeout=20000)
                            # Install missing Restic from the same panel and reconcile after reload.
                            components=backup.get_by_test_id('backup-dependencies');components.get_by_test_id('dependency-install-suite').click()
                            active=backup.get_by_test_id('backup-active-run');expect(active).to_be_visible(timeout=20000)
                            page.reload(wait_until='domcontentloaded');expect(active).to_be_visible(timeout=20000)
                            model['native_restic']=True;model['native_run'].update(state='success',finished=ago())
                            expect(active).to_have_count(0,timeout=20000)
                            expect(backup.get_by_test_id('dependency-install-suite')).to_have_count(0,timeout=20000)
                            assert model['native_calls'].count('dependency-install')==1
                            assert {'shared-storage-list','shared-storage-source','shared-storage-import','shared-storage-connect'}<=set(model['native_calls'])
                            print('W49E_SHARED_STORAGE_DEPENDENCY: PASS / '+locale,flush=True)
                            model.pop('native_shared',None);model.pop('native_restic',None);model.pop('native_profiles',None);model.pop('common_profiles',None);model.pop('common_fixture',None);model['native_run']=None
                        finally:
                            page.goto('about:blank');model['native_management']=False;model['native_tools']=False;model.pop('native_lifecycle',None);model.pop('native_recovery',None);model.pop('native_shared',None);model.pop('native_restic',None);model.pop('native_deploy',None);model.pop('native_deploy_run',None)
                        model.update(secure=True,local_http=False,mode='ready',installed=True,available=False,running=True,autostart=True,polling=False,foundation=copy.deepcopy(initial),generation=7,credential_actions=[],profile_revision='',ssh_fixture_id=sshc['id'])
                        model['foundation']['connections'].append(copy.deepcopy(sshc))
                        origin='http://routerforge-denied.example'
                        denied_start=len(model['calls'])
                        try:
                            page.goto(origin+'/server-hub',wait_until='domcontentloaded');pane=page.locator('.rf-server-hub-page');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                            nas=pane.locator('.rf-device').filter(has=page.get_by_role('heading',name='Fixture NAS',exact=True));nas.get_by_role('button',name='Подробнее' if locale=='ru' else 'Details',exact=True).click();click('Подключения','Connections')
                            row=nas.locator('.rf-connection').filter(has=page.get_by_text('SSH',exact=True));row.get_by_role('button',name='Учётные данные SSH' if locale=='ru' else 'SSH credentials',exact=True).click()
                            expect(row.get_by_text('Ввод учётных данных SSH доступен по внутреннему IP или через HTTPS с авторизацией root.' if locale=='ru' else 'SSH credential entry is available on the private IP or over HTTPS with root authentication.',exact=True)).to_be_visible()
                            expect(row.locator('.ssh-credential input,.ssh-credential textarea')).to_have_count(0)
                            assert '/api/modules/server-manager/ssh-credential' not in model['calls'][denied_start:]
                            assert not errors,errors;assert not transport_errors,transport_errors
                            print('W45C_DOMAIN_HTTP_ROOT_GUARD: PASS / '+locale,flush=True)
                        finally:
                            page.goto('about:blank');origin=BASE_URL;model['secure']=False;model['local_http']=False
                        assert not errors,errors;assert not transport_errors,transport_errors
                        print('BROWSER_FIXTURE: PASS / '+locale+' / catalogue search empty error schema absent recovery responsive App Center',flush=True)
                    except Exception:
                        print("BROWSER ERRORS:",errors,"TRANSPORT:",transport_errors,"CALLS:",model["calls"],flush=True)
                        (work/f"failure-{locale}.json").write_text(json.dumps({"errors":errors,"transport":transport_errors,"calls":model["calls"],"mutations":model["mutations"],"served":served},ensure_ascii=False),encoding="utf-8")
                        try:page.screenshot(path=str(work/f'browser-fail-{locale}.png'),full_page=True)
                        except Exception:pass
                        raise
                    finally:ctx.close()
            finally:b.close()
        assert len(model['mutations'])==50,model['mutations'];assert '/api/modules/server-manager/devices' in model['calls'];print('W44_BROWSER_FIXTURE: PASS / RU EN / INTEGRATIONS NAVIGATION / RFS METRICS / HTTP SECRET ENTRY BLOCKED / W43 REGRESSION',flush=True)
        print('W44D_BROWSER_FIXTURE: PASS / RU EN / COMPACT DASHBOARD / RESOURCE HISTORY / RFS WIZARD / W43 W44 REGRESSION',flush=True)
        print('W44D2_BROWSER_FIXTURE: PASS / RU EN / BOUNDED CARDS / SVG GAUGES / DETAIL NAVIGATION / GAP-AWARE CHARTS',flush=True)
        # Preserve the workflow success contract after every W44/W43 assertion.
        print('W43_BROWSER_FIXTURE: PASS / RU EN',flush=True)
    finally:pass

if __name__=="__main__":
    out=Path(sys.argv[2]);out.mkdir(parents=True,exist_ok=True)
    browser_test(Path(sys.argv[1]),sys.argv[3] if len(sys.argv)>3 else None,out,Path(sys.argv[4]) if len(sys.argv)>4 else None)
