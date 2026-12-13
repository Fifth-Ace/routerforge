"""Exercise the real compiled Monitoring bundle with browser-intercepted, socket-free fixtures."""
import json,pathlib,sys,urllib.parse,datetime
from monitoring_browser_fixture import BASE_URL, fulfill_static
from playwright.sync_api import sync_playwright, expect
from pathlib import Path

def main():
 root=pathlib.Path(sys.argv[1]);out=pathlib.Path(sys.argv[2]);chrome=sys.argv[3] if len(sys.argv)>3 else None
 out.mkdir(parents=True,exist_ok=True)
 stamp=datetime.datetime.now(datetime.timezone.utc).isoformat();incident='a1111111-1111-4111-8111-111111111111';eid='b2222222-2222-4222-8222-222222222222'
 keys=['module','network','watchdog','dns','dns-router','cpu','ram','storage','thermal']
 cfg={'revision':1,'notify':dict.fromkeys(keys,True)};ack=False
 events=[{'id':eid,'time':stamp,'component':'dns','severity':'critical','type':'dns.upstream.down','message':'DNS upstream unhealthy','object_id':'DNS :40500','incident_id':incident,'context':{}}]
 events += [{'id':'fixture-'+str(i),'time':stamp,'component':'monitoring','severity':'info','type':'module.health.up','object_id':'monitoring','context':{}} for i in range(28)]
 events.append({'id':'fixture-tls','time':stamp,'component':'tls','severity':'info','type':'tls.changed','object_id':'example.com:443','context':{}})
 rules={k:{'enabled':k in ('storage','thermal'),'warning':80,'critical':90,'hysteresis':0,'delay_seconds':0,'recovery_seconds':0} for k in ('cpu','ram','storage','thermal')}
 base=BASE_URL
 print('BROWSER TRANSPORT / INTERCEPTED STATIC ASSETS + API / NO LISTENER / NO NETWORK',flush=True)
 with sync_playwright() as p:
   browser=p.chromium.launch(**({'executable_path':chrome} if chrome else {}),headless=True,args=['--disable-background-networking','--disable-component-update','--no-first-run','--disable-default-apps'])
   try:
    for lang,theme in [('ru','forge'),('en','forge'),('ru','custom'),('en','custom')]:
     cfg={'revision':1,'notify':dict.fromkeys(keys,True)};ack=False
     tls_cfg={'schema_version':1,'revision':1,'targets':[]};tls_mutations=[]
     context=browser.new_context(viewport={'width':1365,'height':1000},accept_downloads=True,service_workers='block')
     context.add_init_script('localStorage.setItem("routerforge.settings",'+json.dumps(json.dumps({'locale':lang,'theme':theme,'background':'#f5f5f5' if theme=='custom' else '#0b0d10','text':'#161616' if theme=='custom' else '#f5f7fa'}))+')')
     page=context.new_page();errors=[];unexpected=[];timeline_queries=[];console=[];failed_requests=[];static_files=[];transport_errors=[];page.on('pageerror',lambda e:errors.append(str(e)));page.on('console',lambda msg:console.append(msg.type+': '+msg.text));page.on('requestfailed',lambda req:failed_requests.append(req.url+' / '+str(req.failure)))
     def route(r):
      nonlocal cfg,ack,tls_cfg
      u=urllib.parse.urlsplit(r.request.url);path=u.path
      if not r.request.url.startswith(base+'/'):
       transport_errors.append('OUTSIDE_FIXTURE_ORIGIN '+r.request.url);r.abort();return
      if not path.startswith('/api/'):
       try:fulfill_static(r,root,static_files)
       except Exception as e:
        transport_errors.append(str(e));r.fulfill(status=404,content_type='text/plain',body='Fixture asset unavailable')
       return
      status=200;v={};method=r.request.method
      if path=='/api/catalog':v={'modules':[{'id':'monitoring','installed':True,'service_running':True}],'integrations':[]}
      elif path=='/api/platform/events':
       query=urllib.parse.parse_qs(u.query);timeline_queries.append(query);selected=query.get('incident_id',[''])[0];v={'events':[e for e in events if not selected or e.get('incident_id')==selected],'history_status':'ready','incident_link_overflow':False}
      elif path=='/api/platform/alerts':v={'alerts':[{'id':'dns:test','component':'dns','severity':'critical','state':'active','since':stamp,'context':{'incident_id':incident,'source':'dns-upstream','upstream':'DNS :40500','freshness':'fresh','notification_muted':not cfg['notify']['dns'],**({'acknowledged_at':stamp} if ack else {})}}],'dns_sources':{'dns':'observed','dns-router':'inactive'}}
      elif path=='/api/platform/alert-rules':v={'config':{'schema_version':1,'revision':1,'rules':rules},'episodes':[{'kind':'storage','key':'opt','label':'/opt','state':'normal','severity':'info','freshness':'fresh','value':11.5},{'kind':'thermal','key':'cpu','label':'cpu-thermal','state':'normal','severity':'info','freshness':'fresh','value':61.7}], 'coverage':{k:'fresh' for k in rules},'overflow':False}
      elif path=='/api/platform/alert-delivery':v={'available':True,'revision':1,'telegram':False,'webhook':False,'critical_only':True,'recovery':False,'sent':0,'failed':0,'dropped':0,'last_status':'idle'}
      elif path=='/api/platform/tls-monitor':
       if method=='POST':
        data=r.request.post_data_json;tls_mutations.append(data)
        if data.get('revision')!=tls_cfg['revision'] or len(data.get('targets',[]))>1 or any(t.get('host')!='example.com' or t.get('port')!=443 or t.get('enabled') or t.get('notify') for t in data.get('targets',[])):status=409
        else:tls_cfg={'schema_version':1,'revision':tls_cfg['revision']+1,'targets':data['targets']}
       elif method!='GET':status=405;unexpected.append(method+' '+path)
       v={'available':True,'config':tls_cfg,'observations':{},'max_targets':8,'interval_seconds':1800,'min_spacing_seconds':60,'source':'routerforge-core','baseline_scope':'core-process'}
      elif path=='/api/platform/alert-sources':
       if method=='POST':
        data=r.request.post_data_json
        if data['revision']!=cfg['revision'] or set(data['notify'])!=set(keys):status=409
        else:cfg={'revision':cfg['revision']+1,'notify':data['notify']}
       v={'available':True,'config':cfg}
      elif path=='/api/platform/alert-sources/ack' and method=='POST':
       if r.request.post_data_json!={'id':incident}:status=409
       else:ack=True;v={'ok':True}
      elif path=='/api/modules/system/summary':v={'hostname':'DSTest','kernel':'4.9','architecture':'arm64','cpu_count':2,'process_count':172,'uptime_seconds':51400,'load_1':.03,'load_5':.27,'load_15':.27}
      elif path=='/api/modules/system/cpu':v={'ready':True,'sampled_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'cpus':[{'name':'cpu0','usage_pct':6},{'name':'cpu1','usage_pct':10}]}
      elif path=='/api/modules/system/memory':v={'used_pct':65.2,'used_kb':324505,'total_kb':497664,'available_kb':173159,'cached_kb':166502,'swap_total_kb':1572864,'swap_free_kb':1554432}
      elif path=='/api/modules/system/processes':v={'ready':True,'total':1,'interval_ms':1000,'processes':[{'name':'routerforge-core','pid':1,'user':'root','cpu_pct':8,'rss_kb':1024}]}
      elif path=='/api/modules/thermal/sensors':v={'scanned_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'sensor_count':2,'sensors':[{'id':'soc','name':'SoC','category':'cpu','role':'soc','temp_c':61.4,'status':'normal','warn_c':75,'critical_c':90},{'id':'wifi','name':'Wi-Fi','category':'wifi','temp_c':52,'status':'normal','warn_c':75,'critical_c':90}]}
      elif path=='/api/modules/storage/storage':v={'sampled_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'mounts':[{'mount':'/opt','device':'/dev/sda2','used_pct':1.3,'used_bytes':751500000,'total_bytes':56640000000}],'disks':[{'name':'sda','model':'Silicon-Power64G','size_bytes':63199772672,'rate':{'read_bps':1024,'write_bps':2048}}]}
      elif path=='/api/modules/network/interfaces':v={'sampled_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'interfaces':[{'name':'eth3','display_name':'ISP','default_route_f12':True,'logical_state':'up','rate':{'rx_bps':4096,'tx_bps':92400}},{'name':'br0','logical_state':'up','rate':{'rx_bps':999999,'tx_bps':999999}}]}
      elif path=='/api/modules/network/summary':v={'interface_count':2,'conntrack_count':122,'conntrack_max':32768,'errors':0,'drops':0}
      elif path=='/api/modules/network/routes':v={'routes':[]}
      elif path=='/api/modules/storage/doctor':v={'history':[],'disks':[],'entware':{'mounted':True,'writable':True,'init_present':True,'package_db_present':True},'smartctl_installed':True}
      elif path=='/api/auth/status':v={'auth_required':False,'authenticated':True}
      else:
       if method!='GET':unexpected.append(method+' '+path);status=403
       v={}
      r.fulfill(status=status,content_type='application/json',body=json.dumps(v))
     step='route setup'
     try:
      context.route('**/*',route)
      step='MON-UI-01 overview / live charts';print('BROWSER STEP / '+lang+' / '+theme+' / '+step,flush=True)
      page.goto(base+'/index.html?view=system&locale='+lang,wait_until='domcontentloaded')
      expect(page.locator('[data-mon-overview] .mon-metric')).to_have_count(6,timeout=30000)
      expect(page.locator('[data-mon-charts=system] .rf-chart.compact')).to_have_count(5)
      expect(page.locator('[data-mon-overview]')).to_contain_text('65.2%')
      expect(page.locator('[data-mon-overview]')).to_contain_text('61.4 °C')
      expect(page.locator('[data-mon-overview]')).to_contain_text('8.0%')
      expect(page.locator('[data-mon-charts=system] .rf-chart').nth(3)).to_contain_text('eth3')
      # A flat stroked SVG path can have a zero-height geometric bounding box.
      # Check the visible plot and an actual time-spanning, painted history segment.
      expect(page.locator('[data-mon-charts=system] .rf-chart').first.locator('svg')).to_be_visible(timeout=15000)
      page.wait_for_function("""() => {
        const plot = document.querySelector('[data-mon-charts=system] .rf-chart svg');
        if (!plot || !plot.checkVisibility({checkOpacity:true,checkVisibilityCSS:true})) return false;
        return Array.from(plot.querySelectorAll('.chart-line')).some(line => {
          const style = getComputedStyle(line);
          return line.checkVisibility({checkOpacity:true,checkVisibilityCSS:true}) &&
            style.stroke !== 'none' && style.stroke !== 'transparent' &&
            Number(style.strokeOpacity) > 0 && parseFloat(style.strokeWidth) > 0 &&
            line.getBBox().width > 0 && line.getTotalLength() > 0;
        });
      }""",timeout=15000)
      page.locator('.mon-period').select_option('1')
      expect(page.locator('.mon-workspace .module-selector button')).to_have_count(6)
      page.set_viewport_size({'width':390,'height':844})
      assert page.locator('.mon-workspace .module-selector').evaluate('e=>e.scrollWidth<=e.clientWidth+1'), 'Monitoring tabs must wrap without overflow'
      for button in page.locator('.mon-workspace .module-selector button').all():expect(button).to_be_visible()
      page.screenshot(path=str(out/f'overview-mobile-{lang}-{theme}.png'),full_page=True)
      page.set_viewport_size({'width':1365,'height':1000})
      page.screenshot(path=str(out/f'overview-{lang}-{theme}.png'),full_page=True)
      page.locator('.mon-workspace .module-selector button').nth(1).click()
      expect(page.locator('[data-mon-charts=processes] .rf-chart')).to_have_count(2,timeout=15000)
      expect(page.locator('.process-manager-panel')).to_be_visible()
      page.locator('.mon-workspace .module-selector button').nth(2).click()
      expect(page.locator('[data-mon-charts=thermal] .rf-chart')).to_have_count(1,timeout=15000)
      expect(page.locator('.module-thermal-grid')).to_be_visible()
      expect(page.locator('.rf-thermal-disks')).to_be_visible()
      assert page.locator('.module-thermal-grid').evaluate("e => Boolean(e.compareDocumentPosition(document.querySelector('.rf-thermal-disks')) & Node.DOCUMENT_POSITION_FOLLOWING)"), 'Drive temperatures must follow SoC/Wi-Fi sensors'
      page.locator('.mon-workspace .module-selector button').nth(3).click()
      expect(page.locator('[data-mon-charts=storage] .rf-chart')).to_have_count(1,timeout=15000)
      expect(page.locator('.rf-doctor-health')).to_be_visible()
      page.locator('.mon-workspace .module-selector button').nth(4).click()
      expect(page.locator('[data-mon-charts=network] .rf-chart')).to_have_count(2,timeout=15000)
      page.locator('.mon-workspace .module-selector button').nth(0).click()
      expect(page.locator('[data-mon-overview] .mon-metric')).to_have_count(6,timeout=15000)
      print('MON_UI_01: PASS / '+lang+' / '+theme,flush=True)
      step='load events pane';print('BROWSER STEP / '+lang+' / '+theme+' / '+step,flush=True)
      response=page.goto(base+'/index.html?view=events&locale='+lang,wait_until='domcontentloaded');assert response and response.ok,'fixture navigation failed';page.locator('.event-settings-toggle').wait_for(timeout=30000)
      expect(page.locator('html')).to_have_attribute('lang',lang);expect(page.locator('html')).to_have_attribute('data-theme',theme)
      assert 'index.html' in static_files and any(x.endswith(('.js','.mjs')) for x in static_files),'real compiled assets not served';assert not transport_errors,transport_errors;print('BROWSER STATIC PASS / '+str(len(static_files))+' assets / real bundle',flush=True)
      step='DNS alert and source link';print('BROWSER STEP / '+step,flush=True)
      expect(page.locator('.active-problem')).to_have_count(1,timeout=15000)
      card=page.locator('.active-problem').first;link=card.locator('a[href="/dns"]');expect(link).to_have_attribute('target','_top',timeout=15000)
      step='Events presentation';print('BROWSER STEP / '+step,flush=True)
      expect(card.locator('.event-severity')).to_have_count(1)
      assert card.evaluate("e => {const s=getComputedStyle(e), p=getComputedStyle(e.closest('.current-state'));return s.borderTopStyle==='solid' && parseFloat(s.borderTopWidth)>0 && s.borderTopColor===p.borderTopColor && parseFloat(s.paddingTop)>=8;}"), 'Active problem must use the neutral panel border and padding'
      expect(page.locator('.event-row .event-actions')).to_have_count(25)
      expect(page.locator('.event-settings')).to_be_hidden()
      expect(page.locator('.event-extra-filters')).to_be_hidden()
      expect(page.locator('.managed-normal-row')).to_have_count(2)
      expect(page.locator('.managed-normal-row').first).to_contain_text('11.5 %')
      expect(page.locator('.event-history')).to_be_visible()
      first=page.locator('.event-row').first
      expect(first.locator('.event-expanded')).to_be_hidden()
      first.locator('summary').click();expect(first.locator('.event-expanded')).to_be_visible()
      expect(first.locator('a[href="/dns"]')).to_be_visible()
      first.locator('summary').click();expect(first.locator('.event-expanded')).to_be_hidden()
      page.locator('.event-more button').click();expect(page.locator('.event-row')).to_have_count(30)
      tls_event=page.locator('.event-row').last
      tls_event.locator('summary').click();tls_event.locator('a[href="#tls-certificates"]').click()
      expect(page.locator('.event-settings')).to_be_visible();expect(page.locator('#tls-certificates')).to_be_visible()
      page.locator('.event-settings-toggle').click();expect(page.locator('.event-settings')).to_be_hidden()
      page.locator('.event-category-bar button').nth(1).click();expect(page.locator('.event-row')).to_have_count(1)
      page.locator('.event-category-bar button').first.click();expect(page.locator('.event-row')).to_have_count(25)
      page.locator('.event-filter-toggle').click();expect(page.locator('.event-extra-filters')).to_be_visible()
      page.locator('#event-component').select_option('dns');expect(page.locator('.event-row')).to_have_count(1)
      page.locator('#event-component').select_option('');expect(page.locator('.event-row')).to_have_count(25)
      page.locator('.event-filter-toggle').click();expect(page.locator('.event-extra-filters')).to_be_hidden()
      page.set_viewport_size({'width':390,'height':844})
      assert page.locator('.event-summary').first.evaluate('e=>e.scrollWidth<=e.clientWidth+2'), 'Compact event row overflow'
      page.set_viewport_size({'width':1365,'height':1000})
      page.locator('.event-settings-toggle').click();expect(page.locator('.event-settings')).to_be_visible()
      assert page.locator('.events-dns-sources').evaluate("e => getComputedStyle(e).display==='flex'"), 'DNS source status layout'
      step='source rules save';print('BROWSER STEP / '+step,flush=True)
      pane=page.locator('.source-rules');pane.locator('summary').click();pane.get_by_role('button',name='Настроить' if lang=='ru' else 'Configure',exact=True).click();expect(pane.locator('input[type=checkbox]')).to_have_count(9);pane.locator('input[type=checkbox]').nth(3).uncheck();pane.get_by_role('button',name='Сохранить' if lang=='ru' else 'Save',exact=True).click();expect(pane).to_contain_text('8/9',timeout=15000);assert not cfg['notify']['dns'],'DNS source rule was not saved'
      step='acknowledge incident';print('BROWSER STEP / '+step,flush=True)
      card.get_by_role('button',name='Подтвердить' if lang=='ru' else 'Acknowledge',exact=True).click();card.get_by_text('Подтверждено' if lang=='ru' else 'Acknowledged',exact=True).wait_for(timeout=15000);assert ack,'ack API not called'
      step='incident filter request';print('BROWSER STEP / '+step,flush=True)
      def incident_response(response):
       u=urllib.parse.urlsplit(response.url)
       return u.path=='/api/platform/events' and urllib.parse.parse_qs(u.query).get('incident_id')==[incident] and response.ok
      with page.expect_response(incident_response,timeout=15000):card.get_by_role('button',name='Хронология' if lang=='ru' else 'Timeline',exact=True).click()
      expect(page.locator('.event-row')).to_have_count(1,timeout=15000);assert any(q.get('incident_id')==[incident] for q in timeline_queries),'incident filter not sent'
      step='incident JSON export';print('BROWSER STEP / '+step,flush=True)
      with page.expect_download(timeout=10000) as dl:page.get_by_role('button',name='Экспорт инцидентов' if lang=='ru' else 'Export incidents',exact=True).click()
      export=out/f'export-{lang}-{theme}.json';dl.value.save_as(str(export));data=json.loads(export.read_text(encoding='utf-8'));assert len(data)==1 and data[0]['incident_id']==incident and 'context' not in data[0],'incident export contract'
      step='delivery off by default';print('BROWSER STEP / '+step,flush=True)
      page.locator('.delivery summary').click();checks=page.locator('.delivery input[type=checkbox]');expect(checks).to_have_count(4,timeout=15000);expect(checks.nth(0)).not_to_be_checked();expect(checks.nth(1)).not_to_be_checked()
      step='TLS registry create disabled and delete';print('BROWSER STEP / '+step,flush=True)
      tls=page.locator('.tls-monitor');expect(tls).to_be_visible(timeout=15000)
      tls.locator('input[placeholder="example.com"]').fill('example.com');tls.get_by_role('button',name='Добавить выключенным' if lang=='ru' else 'Add disabled',exact=True).click()
      expect(tls.locator('.tls-target')).to_have_count(1,timeout=15000);assert len(tls_cfg['targets'])==1 and not tls_cfg['targets'][0]['enabled'] and not tls_cfg['targets'][0]['notify']
      tls.get_by_role('button',name='Удалить' if lang=='ru' else 'Delete',exact=True).click();expect(tls.locator('.tls-target')).to_have_count(0,timeout=15000);assert not tls_cfg['targets'] and len(tls_mutations)==2
      page.locator('.event-settings-toggle').click();expect(page.locator('.event-settings')).to_be_hidden()
      step='screenshot and browser error gates';page.screenshot(path=str(out/f'{lang}-{theme}.png'),full_page=True);assert not errors,errors;assert not unexpected,unexpected;assert not transport_errors,transport_errors
     except Exception as e:
      print('BROWSER FAIL / '+lang+' / '+theme+' / '+step+' / '+type(e).__name__+' / '+str(e),flush=True)
      print('FIXTURE TRANSPORT ERRORS: '+repr(transport_errors),flush=True);print('STATIC ASSETS: '+repr(static_files),flush=True);print('PAGE ERRORS: '+repr(errors),flush=True);print('UNEXPECTED API MUTATIONS: '+repr(unexpected),flush=True);print('FAILED REQUESTS: '+repr(failed_requests[-30:]),flush=True)
      prefix=out/f'failure-{lang}-{theme}'
      try:page.screenshot(path=str(prefix)+'.png',full_page=True,timeout=5000)
      except Exception as diag:print('SCREENSHOT DIAGNOSTIC: '+str(diag),flush=True)
      try:Path(str(prefix)+'.html').write_text(page.content(),encoding='utf-8')
      except Exception as diag:print('DOM DIAGNOSTIC: '+str(diag),flush=True)
      Path(str(prefix)+'.json').write_text(json.dumps({'case':lang+'/'+theme,'step':step,'static_assets':static_files,'transport_errors':transport_errors,'error':str(e),'page_errors':errors,'console':console[-80:],'failed_requests':failed_requests[-30:],'unexpected_api':unexpected,'timeline_queries':timeline_queries},ensure_ascii=False,indent=2),encoding='utf-8')
      raise
     context.close();print('BROWSER PASS / '+lang+' / '+theme,flush=True)
   finally:browser.close()
if __name__=='__main__':main()
