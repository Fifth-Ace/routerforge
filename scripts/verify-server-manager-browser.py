import json, sys, urllib.parse
from wave3_browser_fixture import BASE_URL, fulfill_static
from pathlib import Path
from playwright.sync_api import sync_playwright, expect

def browser_test(build, chrome, work):
    model={'mode':'ready','installed':True,'mutations':[],'calls':[]}
    device={'id':'fixture-nas','name':'Fixture NAS','kind':'nas','tags':['storage'],'enabled':True,'revision':1,'connections':[{'id':'fixture-http','adapterId':'http','protocol':'https','transport':'direct','purpose':'monitor','enabled':True}]}
    item={'id':'server-manager','kind':'module','name':'RouterForge Server Module','category':'Monitoring','description':'Fixture catalogue only','source':'routerforge-official','managed':True,'installed':True,'enabled':False,'service_running':False,'lifecycle_managed':True,'version':'0.0.0~w4.2.local','service':'/opt/etc/init.d/S99routerforge-server-manager','detection':{'packages':['routerforge-server-manager']},'compatibility':{'status':'requirements'},'publisher':{'id':'routerforge','name':'RouterForge'},'trust':{'status':'official'},'actions':{'install':False,'update':False,'remove':False}}
    origin=BASE_URL
    served=[];transport_errors=[]
    def catalogue():
        rows=[]
        if model['installed'] or model.get('available'):
            row=dict(item,installed=model['installed'])
            if model.get('available') and not model['installed']:
                row.update(version='',actions={'install':True,'update':False,'remove':False},release={'version':'1~dev.r1.aaaaaaaaaaaa','channel':'dev'})
            rows=[row]
        return {'modules':rows,'integrations':[],'read_only':True,'package_management_enabled':False,'phase':'fixture','release':{'channel':'dev','target':'aarch64-3.10'}}
    def route(r):
        url=r.request.url;path=urllib.parse.urlsplit(url).path;method=r.request.method
        if not url.startswith(origin+'/'):
            transport_errors.append('OUTSIDE_FIXTURE_ORIGIN '+url);r.abort();return
        if not path.startswith('/api/'):
            try:
                if path in ('/server-hub','/server-hub/','/apps','/apps/') and method=='GET':
                    r.fulfill(status=200,content_type='text/html; charset=utf-8',path=str(build/'index.html'));served.append('index.html')
                else:fulfill_static(r,build,served)
            except Exception as e:
                transport_errors.append(str(e));r.fulfill(status=404,body='Fixture asset unavailable')
            return
        model['calls'].append(path)
        status=200;v={}
        if method=='POST' and path=='/api/catalog/refresh':v={'ok':True,'catalog':catalogue()}
        elif method!='GET':model['mutations'].append(method+' '+path);status=405;v={'error':'fixture read only'}
        elif path=='/api/auth/status':v={'required':False,'authenticated':True,'user':'root'}
        elif path=='/api/catalog':v=catalogue()
        elif path=='/api/modules/server-manager/health':
            v={'id':'server-manager','api_version':1,'mode':'catalog-read-only','version':'0.0.0~w4.2.local'}
            if model['mode']=='unavailable':status=503;v={}
        elif path=='/api/modules/server-manager/devices':
            if model['mode']=='error':status=503;v={'error':'CATALOG_UNAVAILABLE'}
            elif model['mode']=='bad-schema':v={'schemaVersion':99,'devices':[]}
            else:v={'schemaVersion':1,'generation':7,'devices':[] if model['mode']=='empty' else [device]}
        elif path=='/api/release-notes/catalog':v={'releases':[]}
        else:v={'items':[],'jobs':[],'total':0}
        r.fulfill(status=status,content_type='application/json',body=json.dumps(v))
    try:
        with sync_playwright() as p:
            b=p.chromium.launch(**({'executable_path':str(chrome)} if chrome else {}),headless=True,args=['--disable-background-networking','--disable-component-update','--no-first-run','--disable-default-apps'])
            try:
                for locale in ('ru','en'):
                    model.update(mode='ready',installed=True,available=False);ctx=b.new_context(viewport={'width':1280,'height':900},service_workers='block');ctx.route('**/*',route);ctx.add_init_script("localStorage.setItem('routerforge.settings', JSON.stringify({locale:"+json.dumps(locale)+"})); localStorage.setItem('routerforge:announcement:server-intro:v1','dismissed');")
                    page=ctx.new_page();errors=[];page.on('pageerror',lambda e:errors.append(str(e)))
                    try:
                        page.goto(origin+'/server-hub',wait_until='domcontentloaded');pane=page.locator('.rf-server-hub-page');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                        expect(pane.get_by_text('Доступность не проверялась' if locale=='ru' else 'Availability not checked',exact=True)).to_be_visible()
                        expect(pane.get_by_text('http',exact=True)).to_be_visible();pane.locator('input').fill('not-found');expect(pane.get_by_text('Ничего не найдено' if locale=='ru' else 'No matching devices',exact=True)).to_be_visible();pane.locator('input').fill('storage');expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible();pane.locator('input').fill('')
                        refresh=pane.get_by_role('button',name='Обновить' if locale=='ru' else 'Refresh',exact=True)
                        for mode,ru,en in [('empty','Каталог пуст. Добавьте устройство в общем каталоге.','Catalogue empty. Add a device in the shared catalogue.'),('error','Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'),('bad-schema','Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'),('unavailable','Server Module не отвечает или не установлен.','Server Module is unavailable or not installed.')]:
                            model['mode']=mode;refresh.click();expect(pane.get_by_text(ru if locale=='ru' else en,exact=True)).to_be_visible(timeout=15000);expect(refresh).to_be_enabled();expect(pane.get_by_role('heading',name='Fixture NAS')).to_have_count(0)
                        model['mode']='ready';refresh.click();expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible(timeout=15000)
                        page.set_viewport_size({'width':390,'height':844});expect(pane.get_by_role('heading',name='Fixture NAS')).to_be_visible();assert pane.evaluate('(x)=>x.scrollWidth<=x.clientWidth+2'), 'horizontal overflow in Server Module'
                        page.set_viewport_size({'width':1280,'height':900});page.goto(origin+'/apps?tab=routerforge',wait_until='domcontentloaded');card=page.locator('.catalog-card').filter(has=page.get_by_role('heading',name='RouterForge Server Module',exact=True));expect(card).to_be_visible(timeout=15000);expect(card.locator('a[href="/server-hub"]')).to_be_visible();expect(page.locator('.rf-server-preview-card')).to_have_count(0)
                        model['installed']=False;page.reload(wait_until='domcontentloaded');expect(page.locator('.rf-server-preview-card')).to_be_visible(timeout=15000);expect(card).to_have_count(0)
                        model['available']=True;page.reload(wait_until='domcontentloaded');expect(card).to_be_visible(timeout=15000);expect(page.locator('.rf-server-preview-card')).to_have_count(0)
                        assert not errors,errors
                        assert not transport_errors,transport_errors
                        assert 'index.html' in served and any(x.endswith('.js') for x in served),served
                        page.screenshot(path=str(work/f'{locale}.png'),full_page=True)
                        print('BROWSER_FIXTURE: PASS / '+locale+' / catalogue search empty error schema absent recovery responsive App Center',flush=True)
                    except Exception:
                        print("BROWSER ERRORS:",errors,"TRANSPORT:",transport_errors,"CALLS:",model["calls"],flush=True)
                        (work/f"failure-{locale}.json").write_text(json.dumps({"errors":errors,"transport":transport_errors,"calls":model["calls"],"mutations":model["mutations"],"served":served},ensure_ascii=False),encoding="utf-8")
                        try:page.screenshot(path=str(work/f'browser-fail-{locale}.png'),full_page=True)
                        except Exception:pass
                        raise
                    finally:ctx.close()
            finally:b.close()
        assert not model['mutations'],model['mutations'];assert '/api/modules/server-manager/devices' in model['calls'];print('W42B_BROWSER_FIXTURE: PASS / RU EN / NO PACKAGE OR SERVICE MUTATIONS',flush=True)
    finally:pass

if __name__=="__main__":
    out=Path(sys.argv[2]);out.mkdir(parents=True,exist_ok=True)
    browser_test(Path(sys.argv[1]),sys.argv[3] if len(sys.argv)>3 else None,out)
