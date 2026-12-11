<script>
  import {rfUi} from './rf-localization.js';
  import {parseF10Filter,formatF10Filter} from './DnsPolicySettings.js';
  let {value='',lists=[],enabled=false,onchange=()=>{}}=$props();
  const t=(ru,en)=>rfUi(ru,en);
  let editing=$state(null), action=$state('block'), match=$state('suffix'), target=$state(''), expires=$state(''), error=$state('');
  function read(text,available){try{return {rows:parseF10Filter(text,available),error:''};}catch(e){return {rows:[],error:String(e.message||e)};}}
  let parsed=$derived(read(value,lists));
  function localDate(iso){if(!iso)return '';const date=new Date(iso);if(!Number.isFinite(date.getTime()))return '';const local=new Date(date.getTime()-date.getTimezoneOffset()*60000);return local.toISOString().slice(0,19);}
  function start(index){if(!enabled||parsed.error)return;const row=parsed.rows[index];editing=index;action=row?.action||'block';match=row?.list_id?'list':row?.match||'suffix';target=row?.list_id||row?.domain||'';expires=localDate(row?.expires_at);error='';}
  function close(){editing=null;error='';}
  function apply(){
    if(!enabled||editing===null||parsed.error)return;
    try{
      const exp=expires?new Date(expires).toISOString().replace(/\.\d{3}Z$/,'Z'):'';
      const item=parseF10Filter([action,match,target.trim(),exp].filter(Boolean).join(' '),lists)[0];
      if(!item)throw Error(t('Укажи домен или список','Select a domain or list'));
      const rows=parsed.rows.slice();if(editing<0)rows.push(item);else{if(!rows[editing])throw Error(t('Черновик изменился','Draft changed'));rows[editing]=item;}
      const next=formatF10Filter(rows);parseF10Filter(next,lists);onchange(next);close();
    }catch(e){error=String(e.message||e);}
  }
  function remove(index){if(!enabled||parsed.error)return;onchange(formatF10Filter(parsed.rows.filter((_,i)=>i!==index)));close();}
  function changeMatch(v){match=v;target='';}
  function displayDate(iso){return iso?new Date(iso).toLocaleString():t('Без срока','No expiry');}
</script>
<div class="f10-editor">
  <div class="f10-editor-head"><strong>{t('Правила фильтрации','Filtering rules')}</strong><span class="rfds-hint">{parsed.rows.length}/128</span><button type="button" class="button" disabled={!enabled||Boolean(parsed.error)||parsed.rows.length>=128} onclick={()=>start(-1)}>{t('+ Добавить правило','+ Add rule')}</button></div>
  {#if parsed.error}<p role="alert" class="f10-error">{parsed.error} · {t('Проверь расширенный редактор.','Review advanced editor.')}</p>{/if}
  {#if !enabled}<p class="rfds-hint">{t('Фильтр выключен. Для редактирования включи его в черновике.','Filter disabled. Enable it in the draft to edit.')}</p>{:else if !parsed.rows.length&&!parsed.error}<p class="rfds-hint">{t('Пока нет правил.','No rules yet.')}</p>{/if}
  {#if parsed.rows.length}<div class="f10-rule-scroll"><table><thead><tr><th>{t('Действие','Action')}</th><th>{t('Домен / список','Domain / list')}</th><th>{t('Срок','Expiry')}</th><th>{t('Действия','Actions')}</th></tr></thead><tbody>{#each parsed.rows as row,index (index)}<tr><td><span class="f10-rule-state" class:block={row.action==='block'}>{row.action==='block'?t('Блок','Block'):t('Разрешить','Allow')}</span></td><td><strong>{row.list_id?(lists.find(x=>x.id===row.list_id)?.label||row.list_id):row.domain}</strong><small>{row.list_id?t('Список','List'):row.match==='exact'?t('Точное','Exact'):row.match==='suffix'?t('Домен и поддомены','Domain and subdomains'):t('Только поддомены','Subdomains only')}</small></td><td>{displayDate(row.expires_at)}</td><td><div class="f10-rule-actions"><button type="button" class="button" disabled={!enabled} onclick={()=>start(index)}>{t('Изменить','Edit')}</button><button type="button" class="button" disabled={!enabled} onclick={()=>remove(index)} aria-label={t('Удалить правило','Remove rule')}>{t('Удалить','Remove')}</button></div></td></tr>{/each}</tbody></table></div>{/if}
  {#if enabled&&editing!==null}
    <div class="f10-rule-form">
      <div class="f10-rule-fields"><label class="field"><span>{t('Действие','Action')}</span><select bind:value={action}><option value="block">{t('Блокировать (REFUSED)','Block (REFUSED)')}</option><option value="allow">{t('Исключение','Allow exception')}</option></select></label><label class="field"><span>{t('Тип совпадения','Match')}</span><select value={match} onchange={e=>changeMatch(e.currentTarget.value)}><option value="suffix">{t('Домен и поддомены','Domain and subdomains')}</option><option value="exact">{t('Точный домен','Exact domain')}</option><option value="subdomains">{t('Только поддомены','Subdomains only')}</option><option value="list" disabled={!lists.length}>{t('Существующий список','Existing list')}</option></select></label></div>
      {#if match==='list'}<label class="field"><span>{t('Список','List')}</span><select bind:value={target}><option value="">{t('Выбери список','Select a list')}</option>{#each lists as l (l.id)}<option value={l.id}>{l.label||l.id}</option>{/each}</select></label>{:else}<label class="field"><span>{t('Домен','Domain')}</span><input type="text" maxlength="253" placeholder="example.org" bind:value={target}/></label>{/if}
      <label class="field"><span>{t('Действует до (местное время; пусто — бессрочно)','Expires (local time; empty — no expiry)')}</span><input type="datetime-local" step="1" bind:value={expires}/></label>
      <div class="f10-rule-actions"><button type="button" class="button" onclick={apply}>{t('В черновик','Add to draft')}</button><button type="button" class="button" onclick={close}>{t('Отмена','Cancel')}</button><span role="alert" class="f10-error">{error}</span></div>
    </div>
  {/if}
  <details><summary>{t('Расширенный редактор и приоритеты','Advanced editor and precedence')}</summary><label class="field"><span>{t('Правила (текстовый формат)','Rules (text format)')}</span><textarea id="f10FilterRules" rows="4" maxlength="65536" spellcheck="false" disabled={!enabled} {value} onchange={e=>{close();onchange(e.currentTarget.value);}} placeholder="block suffix example.org&#10;allow exact ok.example.org&#10;block list my-list"></textarea></label><p class="rfds-hint">{t('allow/block exact/suffix/subdomains домен [RFC3339] или allow/block list ID [RFC3339]. Самый точный домен, exact > suffix > subdomains; при равенстве allow. Истечение проверяется при запросе. Исключение не обходит ACL и не выбирает DNS.','allow/block exact/suffix/subdomains domain [RFC3339] or allow/block list ID [RFC3339]. Most specific domain, exact > suffix > subdomains; allow wins ties. Expiry is evaluated on lookup. Allow does not bypass ACL or select a resolver.')}</p></details>
</div>
<style>
.f10-editor{display:grid;gap:8px;min-width:0}.f10-editor-head,.f10-rule-actions{display:flex;align-items:center;gap:6px;flex-wrap:wrap}.f10-editor-head strong{flex:1;font-size:14px}.f10-editor-head .button,.f10-rule-actions .button{width:auto;min-height:32px;padding:5px 9px;font-size:12px}.f10-rule-scroll{max-height:300px;overflow:auto;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-control)}.f10-rule-scroll table{border-collapse:collapse;min-width:460px;width:100%;font-size:12px;text-align:left}.f10-rule-scroll th,.f10-rule-scroll td{padding:7px 8px;border-bottom:1px solid var(--rfds-border);vertical-align:middle}.f10-rule-scroll th{color:var(--rfds-muted);background:var(--rfds-surface-2);position:sticky;top:0;font-size:11px}.f10-rule-scroll td strong,.f10-rule-scroll td small{display:block;overflow-wrap:anywhere}.f10-rule-scroll td small{font-size:11px;color:var(--rfds-muted)}.f10-rule-state{color:var(--rfds-accent);font-weight:600}.f10-rule-state.block,.f10-error{color:var(--rfds-danger)}.f10-rule-form{display:grid;gap:10px;padding:10px;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-control);background:var(--rfds-surface)}.f10-rule-fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,180px),1fr));gap:10px}.f10-editor details{border-top:1px solid var(--rfds-border);padding-top:7px}.f10-editor summary{cursor:pointer;color:var(--rfds-muted);font-size:12px}.f10-editor details .field{margin-top:7px}.f10-editor p{margin:0}.f10-editor .f10-error{font-size:12px}
</style>
