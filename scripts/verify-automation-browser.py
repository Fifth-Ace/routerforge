"""Real built Admin UI against bounded, in-memory Automation API fixtures. No router or network mutations."""
import datetime
import json
import pathlib
import sys
import urllib.parse
from playwright.sync_api import sync_playwright, expect
from monitoring_browser_fixture import BASE_URL, fulfill_static


def main():
    root, out = map(pathlib.Path, sys.argv[1:3])
    chrome = sys.argv[3] if len(sys.argv) > 3 else None
    out.mkdir(parents=True, exist_ok=True)
    ruleid = '12345678-1234-4234-8234-123456789abc'
    token = '22345678-1234-4234-8234-123456789abc'
    with sync_playwright() as p:
        browser = p.chromium.launch(**({'executable_path': chrome} if chrome else {}), headless=True, args=['--disable-background-networking','--disable-component-update','--no-first-run','--disable-default-apps'])
        try:
            for locale in ('ru', 'en'):
                for theme in ('forge', 'custom'):
                    state = {'schema_version':1, 'revision': 1, 'rules': [], 'journal': []}
                    mutations, errors, static, transport = [], [], [], []
                    restart_preview_state = 'stopped'
                    context = browser.new_context(viewport={'width':1365,'height':1000}, service_workers='block')
                    context.add_init_script('localStorage.setItem("routerforge.settings",'+json.dumps(json.dumps({'locale':locale,'theme':theme,'background':'#f5f5f5' if theme=='custom' else '#0b0d10','text':'#161616' if theme=='custom' else '#f5f7fa'}))+')')
                    page = context.new_page()
                    page.on('pageerror', lambda e: errors.append(str(e)))
                    def route(r):
                        path = urllib.parse.urlsplit(r.request.url).path
                        if not r.request.url.startswith(BASE_URL+'/'):
                            transport.append('outside fixture '+r.request.url);r.abort();return
                        if not path.startswith('/api/'):
                            try: fulfill_static(r, root, static)
                            except Exception as e: transport.append(str(e));r.fulfill(status=404,body='fixture asset unavailable')
                            return
                        method = r.request.method; status=200; data={}
                        if path == '/api/platform/automation':
                            if method == 'POST':
                                body = r.request.post_data_json
                                op = body.get('operation');mutations.append(op)
                                if body.get('revision') != state['revision']: status=409
                                elif op == 'create' and not state['rules'] and body.get('trigger')=='interval' and body.get('source')=='dns' and body.get('action')=='inspect' and body.get('minutes')==15:
                                    state['rules']=[{'id':ruleid,'trigger':'interval','source':'dns','action':'inspect','minutes':15,'enabled':False,'last_run':'0001-01-01T00:00:00Z','next_due':'0001-01-01T00:00:00Z'}]
                                elif op == 'create' and not state['rules'] and body.get('trigger')=='service-down' and body.get('source')=='S51nfqws2' and body.get('action')=='restart' and body.get('minutes')==30:
                                    state['rules']=[{'id':ruleid,'trigger':'service-down','source':'S51nfqws2','action':'restart','minutes':30,'enabled':False,'last_run':'0001-01-01T00:00:00Z','next_due':'0001-01-01T00:00:00Z'}]
                                elif op == 'enable' and body.get('id')==ruleid and body.get('preview')==token and state['rules'] and not state['rules'][0]['enabled'] and (state['rules'][0]['action']!='restart' or restart_preview_state=='running'):
                                    state['rules'][0]['enabled']=True;state['rules'][0]['next_due']=(datetime.datetime.now(datetime.timezone.utc)+datetime.timedelta(minutes=state['rules'][0]['minutes'])).isoformat()
                                elif op == 'disable' and body.get('id')==ruleid and state['rules'] and state['rules'][0]['enabled']:state['rules'][0]['enabled']=False
                                elif op == 'delete' and body.get('id')==ruleid and state['rules'] and not state['rules'][0]['enabled']:state['rules']=[]
                                else: status=400
                                if status==200:state['revision']+=1
                            elif method!='GET':status=405
                            data={'available':True,'state':state,'max_rules':8,'restart_available':True,'restart_in_flight':False}
                        elif path == '/api/platform/automation/preview' and method=='POST':
                            body=r.request.post_data_json
                            if body.get('revision')!=state['revision'] or body.get('id')!=ruleid or not state['rules']:status=409
                            elif state['rules'][0]['action']=='restart':
                                data={'preview':token if restart_preview_state=='running' else '', 'action':'restart','source':'S51nfqws2','trigger':'service-down','minutes':30,'fresh_critical':0,'would_run':False,'can_enable':restart_preview_state=='running','service_state':restart_preview_state,'external_delivery_possible':False,'executed':False}
                            else: data={'preview':token,'action':'inspect','source':'dns','trigger':'interval','minutes':15,'fresh_critical':1,'would_run':True,'external_delivery_possible':False,'executed':False}
                        elif path=='/api/catalog':data={'modules':[{'id':'admin','installed':True,'service_running':True}],'integrations':[]}
                        elif path=='/api/auth/status':data={'auth_required':False,'authenticated':True}
                        elif method!='GET':transport.append('unexpected API mutation '+method+' '+path);status=403
                        r.fulfill(status=status,content_type='application/json',body=json.dumps(data))
                    context.route('**/*',route)
                    tr=lambda ru,en:ru if locale=='ru' else en
                    step='load'
                    try:
                        response=page.goto(BASE_URL+'/index.html?view=maintenance&locale='+locale,wait_until='domcontentloaded')
                        assert response and response.ok
                        pane=page.locator('.automation-center');expect(pane).to_be_visible(timeout=30000)
                        expect(pane.get_by_text(tr('Нет правил. Автоматических действий нет.','No rules. No automatic actions.'),exact=True)).to_be_visible(timeout=15000)
                        assert 'index.html' in static and any(x.endswith(('.js','.mjs')) for x in static)
                        step='create disabled'
                        pane.get_by_role('button',name=tr('Создать выключенным','Create disabled'),exact=True).click()
                        expect(pane.locator('.automation-rule')).to_have_count(1,timeout=15000)
                        assert not state['rules'][0]['enabled']
                        step='dry run and explicit permission'
                        pane.get_by_role('button',name='Dry-run',exact=True).click()
                        enable=pane.get_by_role('button',name=tr('Включить правило','Enable rule'),exact=True)
                        expect(enable).to_be_disabled(timeout=15000);assert mutations==['create']
                        pane.locator('.automation-preview input[type=checkbox]').check();enable.click()
                        expect(pane.get_by_role('button',name=tr('Выключить','Disable'),exact=True)).to_be_visible(timeout=15000)
                        assert state['rules'][0]['enabled']
                        step='disable and delete'
                        pane.get_by_role('button',name=tr('Выключить','Disable'),exact=True).click()
                        delete=pane.get_by_role('button',name=tr('Удалить','Delete'),exact=True)
                        expect(delete).to_be_visible(timeout=15000);delete.click()
                        expect(pane.locator('.automation-rule')).to_have_count(0,timeout=15000)
                        assert mutations==['create','enable','disable','delete'] and not state['rules']
                        step='restart rule create disabled'
                        form=pane.locator('.automation-form')
                        form.locator('select').nth(0).select_option('service-down')
                        form.locator('select').nth(1).select_option('S51nfqws2')
                        form.locator('select').nth(2).select_option('restart')
                        form.locator('input[type=number]').fill('30')
                        pane.get_by_role('button',name=tr('Создать выключенным','Create disabled'),exact=True).click()
                        expect(pane.locator('.automation-rule')).to_have_count(1,timeout=15000)
                        assert state['rules'][0]['action']=='restart' and not state['rules'][0]['enabled']
                        step='restart dry-run stopped: activation denied'
                        pane.get_by_role('button',name='Dry-run',exact=True).click()
                        expect(pane.locator('.automation-preview')).to_contain_text(tr('Остановлена','Stopped'),timeout=15000)
                        expect(enable).to_have_count(0)
                        assert mutations==['create','enable','disable','delete','create']
                        step='restart dry-run running: explicit authorization'
                        restart_preview_state='running'
                        pane.get_by_role('button',name='Dry-run',exact=True).click()
                        expect(enable).to_be_disabled(timeout=15000)
                        pane.locator('.automation-preview input[type=checkbox]').check();enable.click()
                        expect(pane.get_by_role('button',name=tr('Выключить','Disable'),exact=True)).to_be_visible(timeout=15000)
                        assert state['rules'][0]['enabled']
                        step='restart rule disarm and delete'
                        pane.get_by_role('button',name=tr('Выключить','Disable'),exact=True).click()
                        expect(delete).to_be_visible(timeout=15000);delete.click()
                        expect(pane.locator('.automation-rule')).to_have_count(0,timeout=15000)
                        assert mutations==['create','enable','disable','delete']*2 and not state['rules']
                        step='final gates'
                        assert not errors,errors;assert not transport,transport
                        page.screenshot(path=str(out/f'f09-{locale}-{theme}.png'),full_page=True)
                        print(f'F09 BROWSER PASS / {locale} / {theme}',flush=True)
                    except Exception as e:
                        print(f'F09 BROWSER FAIL / {locale} / {theme} / {step}: {e}',flush=True)
                        print('PAGE ERRORS:',errors,'TRANSPORT:',transport,'MUTATIONS:',mutations,flush=True)
                        try:page.screenshot(path=str(out/f'f09-fail-{locale}-{theme}.png'),timeout=5000)
                        except Exception:pass
                        raise
                    finally:context.close()
        finally:browser.close()
if __name__=='__main__':main()
