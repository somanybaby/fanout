package main

const selectionHTML = `
<style>
.ip-tools{display:flex;flex-wrap:wrap;gap:8px;margin:12px 0}.ip-tools input,.ip-tools select{width:auto;min-width:130px}.ip-scroll{overflow:auto;max-height:55vh}.ip-table{width:100%;border-collapse:collapse;min-width:850px;font-size:12px}.ip-table th,.ip-table td{padding:10px;text-align:left;border-bottom:1px solid var(--line);vertical-align:top}.ip-table th{position:sticky;top:0;background:var(--panel)}.ip-sub{display:block;color:var(--muted);font-size:11px;margin-top:4px}.ip-tag{color:var(--accent)}.ip-row-acts{display:flex;gap:5px;flex-wrap:wrap}.ip-info{padding:10px 12px;border:1px solid var(--line);border-radius:5px;line-height:1.8;margin:10px 0}.ip-note{font-size:12px;color:var(--muted);line-height:1.8}.ip-mini{display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin:6px 0}.ip-mini select{width:auto;min-width:110px}
</style>
<div class="modal" id="ip-browser"><div class="sheet" style="width:min(96vw,1180px);max-width:1180px"><div class="head"><h2>选择出口 IP</h2><span class="spacer"></span><button id="ip-close">关闭</button></div><div class="body">
 <div class="ip-tools"><select id="ip-target" aria-label="选用到哪个出口"></select><select id="ip-country" aria-label="筛选国家"></select><input id="ip-search" type="search" placeholder="搜索 IP、运营商、地区"><select id="ip-filter" aria-label="筛选状态"><option value="all">全部候选</option><option value="favorite">已收藏</option><option value="blocked">已排除</option></select><select id="ip-sort" aria-label="排序"><option value="quality">实测质量优先</option><option value="latency">HTTPS 耗时优先</option><option value="favorite">收藏优先</option></select><button id="ip-reload">刷新目录</button></div>
 <div class="ip-note">公布地址用于连接 VPN，实际出口需连接核验。测速是服务器经出口访问 HTTPS 的耗时，不能代表手机延迟。地区以 IP 定位为准，可能存在偏差。</div>
 <div class="ip-info"><div class="ip-mini"><label><input type="checkbox" id="ip-verify-hourly"> 每 1 小时自动核验</label><button id="ip-verify-all">全部核验</button><button id="ip-verify-cancel">停止本轮</button></div><div class="ip-note">对全部国家候选排队，日本优先；上一轮未完成不叠加。只核验连接、实际出口、地区及运营商，不批量查询 IPPure。风险分请用单个“试连”；选用时仍须不高于 20（含 20）。不会自动选用候选或更换当前出口。</div><div id="ip-verify-status" class="ip-note" aria-live="polite"></div></div>
 <div class="ip-info"><label><input type="checkbox" id="ip-pc-enabled"> 换 IP 后查询 ProxyCheck（仅供参考）</label><div class="ip-note">只查询正式出口实际变更后的 IP，不每小时查询、不批量查询候选、不查询试连。首次启用补查当前出口一次；同一 IP 不因缓存过期或重启重复查询，查询失败也不定时重试。重新保存 Key 或关闭后重新开启可补查当前出口。分数、代理/VPN/机房标记只作参考，不参与排序、接入或换 IP；准入与风险轮换由 IPPure 判断。近 24 小时最多 1,000 次，继续遵守限频与提供方额度。</div><div class="ip-mini"><input id="ip-pc-key" type="password" autocomplete="new-password" aria-label="ProxyCheck Private API Key" placeholder="粘贴 Private API Key" style="min-width:170px;flex:1"><button id="ip-pc-save">保存 Key 并启用</button><a href="https://proxycheck.io/pricing/" target="_blank" rel="noopener noreferrer">免费注册</a></div><div id="ip-pc-status" class="ip-note" aria-live="polite"></div></div>
 <div class="ip-info"><label><input type="checkbox" id="ip-risk"> 启用 IPPure 风险筛选：仅接入风险分 &le;20 的出口</label><div class="ip-note">新出口必须不高于 20（含 20）；当前 IP 每 60 分钟复查，高于 20 才提前轮换。默认每 24 小时轮换。先核验同地区、再同国候选；查询失败保留当前出口并重试。缓存 30 分钟，低频访问公开 API；评分不保证 AI 或影视解锁。</div></div>
 <div class="ip-info"><label><input type="checkbox" id="ip-tg-enabled"> 更换 IP 后通知 Telegram（点击保存生效）</label><div class="ip-note">新出口核验通过且入站绑定成功后通知：原 IP、新 IP、IPPure 风险分、下次计划轮换时间（UTC+8）。相同 IP 重连、候选试连和失败切换不通知。请先向自己的机器人发送 /start；保存后可发送测试通知，不会更换 IP。</div><div class="ip-mini"><input id="ip-tg-token" type="password" autocomplete="new-password" aria-label="Telegram Bot Token" placeholder="Bot Token（留空保留已保存 Token）" style="min-width:220px;flex:1"><input id="ip-tg-chat" aria-label="Telegram Chat ID" placeholder="Chat ID，例如 123456789 或 -100…" style="min-width:210px;flex:1"><button id="ip-tg-save">保存通知设置</button><button id="ip-tg-test" disabled>发送测试通知</button></div><div id="ip-tg-status" class="ip-note" aria-live="polite"></div></div>
 <div id="ip-status" class="ip-note" aria-live="polite"></div><div class="ip-scroll"><table class="ip-table"><thead><tr><th>IP / 状态</th><th>国家 / 地区</th><th>运营商 / 风险分</th><th>实测与历史</th><th>操作</th></tr></thead><tbody id="ip-rows"></tbody></table></div>
 <details><summary>收藏与排除记录（包含已离开目录的 IP）</summary><div id="ip-marks"></div></details>
</div></div></div>
<div class="modal" id="ip-choice"><div class="sheet"><div class="head"><h2>选用 IP</h2><span class="spacer"></span><button id="ip-choice-close">取消</button></div><div class="body"><div id="ip-choice-info" class="ip-info"></div>
 <label class="f"><span>选择模式</span><select id="ip-mode"><option value="preferred">首选 IP，失效后允许同国接替</option><option value="strict">严格锁定 IP，失效后暂停并重试</option><option value="auto">自动选择，同地区优先、同国备用</option></select></label>
 <label class="f" id="ip-expected-wrap"><span>预期的实际出口 IPv4</span><input id="ip-expected" placeholder="先试连获取实际出口 IP"><small>使用试连结果中的实际出口 IP。首选 IP 失效时允许同国接替，严格锁定时只接受指定 IP。</small></label>
 <label class="f" id="ip-new-rotation-wrap"><span>定时轮换</span><select id="ip-new-rotation"><option value="1440">每 24 小时轮换</option><option value="60">每 1 小时轮换</option><option value="360">每 6 小时轮换</option><option value="720">每 12 小时轮换</option><option value="2880">每 48 小时轮换</option><option value="0">关闭定时轮换</option></select></label>
 <label class="f" id="ip-template-wrap"><span>创建节点链接</span><select id="ip-template"></select><small>按模板复制新入站；原直连的端口和凭据保持。</small></label>
 <div class="ip-note">定时轮换可在出口下设置。严格锁定时轮换关闭；查无合格出口时保持阻断。</div><div id="ip-choice-error" class="errline" aria-live="polite"></div>
 </div><div class="foot"><span class="spacer"></span><button class="primary" id="ip-apply">选用</button></div></div></div>
<div class="modal" id="ip-history"><div class="sheet" style="width:min(96vw,1000px);max-width:1000px"><div class="head"><h2>IP 切换记录</h2><span class="spacer"></span><button id="ip-history-close">关闭</button></div><div class="body"><p class="ip-note">保存最近 200 条核验、切换和失败记录；时间按浏览器所在时区显示。</p><div class="ip-scroll" id="ip-history-body"></div></div></div></div>
<script>
let ipRows=[],ipMarks={},ipPicked=null,ipRefreshing=false,ipTelegramDirty=false;
const ipModeLabel=p=>({auto:'自动选择',preferred:'首选 IP',strict:'严格锁定'})[(p||{}).mode]||'自动选择';
const ipTime=v=>v&&!v.startsWith('0001')?new Date(v).toLocaleString():'尚未检测';
const ipRiskLabel=r=>r&&r.score!==null&&r.score!==undefined?String(r.score)+(r.expires_at&&new Date(r.expires_at)<new Date()?' · 已过期，接入前重查':r.status==='pass'?' · 可接入':' · 新候选不接入'):'未查询';
const ipHours=n=>n>0?(n/3600).toFixed(1)+' 小时':'—';
const ipBool=v=>v===true?'是':v===false?'否':'未知';
function ipProxycheckLabel(r){if(!r||r.score===null||r.score===undefined)return r&&r.status==='unknown'?'查询失败，待重试':'待查询';return String(r.score)+' · VPN：'+ipBool(r.vpn)+' · 代理：'+ipBool(r.proxy)+' · 机房：'+ipBool(r.hosting)+(r.expires_at&&new Date(r.expires_at)<new Date()?' · 缓存已过期':'')}
function ipProxycheckRender(s){$('#ip-pc-enabled').checked=!!s.enabled;$('#ip-pc-key').placeholder=s.key_configured?'已保存，可填写新 Key 替换':'粘贴 Private API Key';$('#ip-pc-status').textContent=(s.key_configured?'Key 已保存（不回显）':'尚未配置 Key')+' · '+'仅换 IP 后查询 · 分数仅供参考'+' · 本实例近 24 小时：'+(s.used_24h||0)+' / '+(s.limit_24h||1000)+(s.last_error?' · '+s.last_error:'')+(s.blocked_until&&new Date(s.blocked_until)>new Date()?' · 暂停至 '+ipTime(s.blocked_until):'')}
async function ipProxycheckSave(body){const s=await api('/api/ip/proxycheck',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});ipProxycheckRender(s);return s}
function ipTelegramRender(s,force=false){if(force||!ipTelegramDirty){$('#ip-tg-enabled').checked=!!s.enabled;$('#ip-tg-chat').value=s.chat_id||'';}$('#ip-tg-token').placeholder=s.token_configured?'Token 已保存（不回显），留空保留':'Telegram Bot Token（仅保存到服务器私有文件）';$('#ip-tg-test').disabled=ipTelegramDirty||!s.token_configured||!s.chat_id;$('#ip-tg-status').textContent=(s.enabled?'通知已开启':'通知未开启')+' · '+(s.token_configured?'Token 已保存':'尚未配置 Token')+' · 待发送 '+(s.pending||0)+' · 最近成功：'+(s.last_sent_at&&!s.last_sent_at.startsWith('0001')?ipTime(s.last_sent_at):'尚未发送')+(s.last_error?' · '+s.last_error:'')+(ipTelegramDirty?' · 设置已修改，请点击保存':'')}
function ipConnectionLabel(n){
 const v=n.verification||{}, q=n.quality||{}, now=Date.now();
 if(n.active_slot)return '出口 '+n.active_slot+' 使用中';
 if(n.blocked)return '已排除';
 if(v.status==='checking')return '正在核验连接';
 if(Date.parse(q.handshake_retry_at)>now)return 'VPN 握手冷却至 '+ipTime(q.handshake_retry_at);
 if(v.status==='failed')return '上次连接核验失败';
 if(Date.parse(q.last_https_pass)>now-3600000)return '近期 HTTPS 已通过';
 if(v.status==='pass')return v.checked_at&&now-new Date(v.checked_at)>3600000?'连接曾通过，待复查':'连接已核验';
 if(v.status==='skipped')return '本轮已跳过';
 return n.identity.ip?'出口信息已核验':'待连接核验';
}
function ipVerificationRender(v){const s=v.state||{},running=!!s.current||(s.queue||[]).length>0;$('#ip-verify-hourly').checked=!!s.auto_hourly;$('#ip-verify-all').disabled=running;$('#ip-verify-cancel').disabled=!running;const labels={idle:'尚未开始',queued:'排队中',running:'核验中',waiting:'等待资源',finished:'本轮完成',cancelled:'本轮已停止',error:'任务暂停'};$('#ip-verify-status').textContent=(labels[s.status]||s.status||'尚未开始')+' · '+(s.completed||0)+' / '+(s.total||0)+' · 连接通过 '+(s.passed||0)+' · 失败 '+(s.failed||0)+' · 跳过 '+(s.skipped||0)+(s.current?' · 当前：'+s.current:'')+(s.auto_hourly?' · 下次调度：'+ipTime(s.next_run):'')+(s.message?' · '+s.message:'')}
async function ipVerificationAction(body){const v=await api('/api/ip/verification',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});ipVerificationRender(v);return v}
const ipOpenButton=document.createElement('button');ipOpenButton.id='ip-open-all';ipOpenButton.textContent='IP 列表';ipOpenButton.hidden=true;$('#newexit').before(ipOpenButton);
ipOpenButton.onclick=()=>ipOpen(0);
$('#ip-close').onclick=()=>uiNavigate('overview');$('#ip-choice-close').onclick=()=>$('#ip-choice').classList.remove('open');$('#ip-history-close').onclick=()=>$('#ip-history').classList.remove('open');
document.querySelectorAll('#ip-browser,#ip-choice,#ip-history').forEach(m=>m.addEventListener('click',e=>{if(e.target===m)m.classList.remove('open')}));
async function ipOpen(slot){
 $('#ip-target').innerHTML='<option value="0">新建出口（使用空闲位置）</option>'+view.exits.map(e=>'<option value="'+e.slot+'">出口 '+e.slot+' · '+esc(e.exit_ip||e.region)+'</option>').join('');$('#ip-target').value=slot||0;
 uiNavigate('ips');try{await ipLoad(true)}catch(e){$('#ip-status').textContent=e.message;}
}
async function ipLoad(reset){
 if(ipRefreshing)return;ipRefreshing=true;$('#ip-status').textContent='读取目录与检测记录…';
 try{
  const all=await Promise.allSettled([api('/api/candidates'),api('/api/ip/marks'),api('/api/ip/risk'),api('/api/ip/verification'),api('/api/ip/proxycheck'),api('/api/telegram')]);
  if(all[0].status!=='fulfilled')throw all[0].reason;
  const catalog=all[0].value;
  ipRows=(catalog.nodes||[]).map(n=>Object.assign({},n,{identity:n.identity||{},quality:n.quality||{},advertised_speed_mbps:Number(n.advertised_speed_mbps)||0}));
  if(all[1].status==='fulfilled')ipMarks=all[1].value||{};
  if(all[2].status==='fulfilled')$('#ip-risk').checked=all[2].value.enabled;
  if(all[3].status==='fulfilled')ipVerificationRender(all[3].value);
  if(all[4].status==='fulfilled')ipProxycheckRender(all[4].value);
  if(all[5].status==='fulfilled')ipTelegramRender(all[5].value);
  const prev=$('#ip-country').value;const countries=[...new Map(ipRows.map(n=>[n.country,n.country_name||n.country])).entries()].filter(x=>x[0]).sort((a,b)=>a[0]==='JP'?-1:b[0]==='JP'?1:a[0].localeCompare(b[0]));
  $('#ip-country').innerHTML='<option value="">全部国家</option>'+countries.map(c=>'<option value="'+esc(c[0])+'">'+esc(c[1])+'</option>').join('');
  const target=view.exits.find(e=>e.slot===Number($('#ip-target').value));$('#ip-country').value=target?(target.selection?.country||target.identity?.country||target.region):reset?(countries.some(c=>c[0]==='JP')?'JP':''):prev;$('#ip-country').disabled=!!target;
  $('#ip-status').textContent=ipCatalogStatus(catalog);ipRender();
 }finally{ipRefreshing=false}
}
function ipCatalogStatus(catalog){
 const count=(catalog.nodes||[]).length+' 个候选';
 const time=ipTime(catalog.fetched);
 if(catalog.catalog_state==='cached')return count+' · 当前显示缓存，系统会自动重试 · 上次成功获取：'+time;
 if(catalog.catalog_state==='partial')return count+' · 部分来源已更新，其余显示缓存 · 最近获取：'+time;
 if(catalog.catalog_state==='loading')return '正在获取候选目录…';
 if(catalog.catalog_state==='unavailable')return '暂时无法获取候选目录，系统会自动重试';
 return count+' · 目录更新：'+time;
}
function ipRender(){
 const kw=$('#ip-search').value.trim().toLowerCase(),country=$('#ip-country').value,filter=$('#ip-filter').value,order=$('#ip-sort').value;
 const rows=ipRows.filter(n=>(!country||n.country===country)&&(filter!=='favorite'||n.favorite)&&(filter!=='blocked'||n.blocked)&&(!kw||[n.ip,n.host,n.country_name,n.identity.ip,n.identity.operator,n.identity.region,n.identity.city].join(' ').toLowerCase().includes(kw)));
 rows.sort((a,b)=>{const qa=a.quality,qb=b.quality;if(order==='favorite'&&a.favorite!==b.favorite)return a.favorite?-1:1;if(order==='latency')return (qa.latency_ms||Infinity)-(qb.latency_ms||Infinity);const ratio=q=>(q.successes||0)/Math.max(1,(q.successes||0)+(q.failures||0));return Number(a.blocked)-Number(b.blocked)||ratio(qb)-ratio(qa)||(qa.latency_ms||Infinity)-(qb.latency_ms||Infinity)});
 $('#ip-rows').innerHTML=rows.map(n=>{const q=n.quality,identity=n.identity,total=(q.successes||0)+(q.failures||0);const pct=total?Math.round(100*q.successes/total)+'% / '+total+' 次':'尚未测量';
  const v=n.verification||{};
  return '<tr><td><b>'+esc(identity.ip||n.ip||'地址待核验')+'</b><small class="ip-sub">公布地址：'+esc(n.ip||'—')+'</small><small class="ip-sub">'+esc(ipConnectionLabel(n))+(n.favorite?' · 已收藏':'')+'</small></td><td>'+esc(n.country_name)+'<small class="ip-sub">'+esc([identity.region,identity.city].filter(Boolean).join(' · ')||'地区待核验')+'</small></td><td>'+esc(identity.operator||'待核验')+'<small class="ip-sub">IPPure：'+esc(ipRiskLabel(n.risk))+'</small><small class="ip-sub">ProxyCheck：'+esc(ipProxycheckLabel(n.proxycheck))+'</small><small class="ip-sub">ProxyCheck 检测：'+esc(ipTime((n.proxycheck||{}).checked_at))+'</small></td><td>'+pct+'<small class="ip-sub">HTTPS：'+(q.latency_ms?Math.round(q.latency_ms)+' ms':'尚未测量')+' · 连续运行：'+ipHours(n.stable_seconds)+'</small><small class="ip-sub">来源公布带宽：'+n.advertised_speed_mbps.toFixed(0)+' Mbps（非实测）</small><small class="ip-sub">'+ipTime(v.checked_at||q.last_checked)+'</small>'+(v.detail?'<small class="ip-sub">'+esc(v.detail)+'</small>':'')+'</td><td><div class="ip-row-acts"><button data-ip-use="'+esc(n.host)+'" '+(n.blocked?'disabled':'')+'>选用</button><button data-ip-trial="'+esc(n.host)+'" '+(n.active_slot||n.blocked?'disabled':'')+'>试连</button><button data-ip-star="'+esc(n.host)+'">'+(n.favorite?'取消收藏':'收藏')+'</button><button data-ip-ban="'+esc(n.host)+'">'+(n.blocked?'取消排除':'排除')+'</button></div></td></tr>'}).join('')||'<tr><td colspan="5">当前筛选没有候选，请更换国家或筛选条件。</td></tr>';
 $('#ip-marks').innerHTML=Object.entries(ipMarks).filter(x=>x[1].favorite||x[1].blocked).map(([ip,m])=>'<div class="ip-mini"><span>'+esc(ip)+' · '+(m.favorite?'已收藏 ':'')+(m.blocked?'已排除':'')+'</span><button data-ip-clear="'+esc(ip)+'">清除记录</button></div>').join('')||'<p class="ip-note">暂无记录</p>';
}
['ip-country','ip-filter','ip-sort'].forEach(id=>$('#'+id).onchange=ipRender);$('#ip-search').oninput=ipRender;
$('#ip-target').onchange=()=>ipLoad(true).catch(e=>toast(e.message,true));
$('#ip-reload').onclick=async e=>{
 const button=e.currentTarget;
 button.disabled=true;
 try{
  const result=await api('/api/refresh',{method:'POST'});
  await ipLoad(false);
  if(result.catalog_state==='cached')toast('上游暂不可用，已保留候选目录',true);
 }catch(err){toast(err.message,true);await ipLoad(false).catch(()=>{});}
 finally{button.disabled=false;}
};
$('#ip-risk').onchange=async e=>{const enabled=e.target.checked;try{await api('/api/ip/risk',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({enabled})});toast('风险筛选已'+(enabled?'开启':'关闭'))}catch(err){e.target.checked=!enabled;toast(err.message,true)}};
$('#ip-pc-save').onclick=async e=>{const el=$('#ip-pc-key'),key=el.value.trim();if(!key){toast('请填写 Private API Key',true);return}e.target.disabled=true;try{await ipProxycheckSave({enabled:true,api_key:key});el.value='';toast('Key 已保存，将补查当前出口一次；之后只在 IP 变更后查询')}catch(err){toast(err.message,true)}finally{e.target.disabled=false}};
$('#ip-pc-enabled').onchange=async e=>{const enabled=e.target.checked;e.target.disabled=true;try{await ipProxycheckSave({enabled})}catch(err){e.target.checked=!enabled;toast(err.message,true)}finally{e.target.disabled=false}};
['ip-tg-enabled','ip-tg-token','ip-tg-chat'].forEach(id=>$('#'+id).addEventListener('input',()=>{ipTelegramDirty=true;$('#ip-tg-test').disabled=true;$('#ip-tg-status').textContent='设置已修改，请点击保存后再测试';}));
$('#ip-tg-save').onclick=async e=>{const body={enabled:$('#ip-tg-enabled').checked,chat_id:$('#ip-tg-chat').value.trim()},token=$('#ip-tg-token').value.trim();if(token)body.bot_token=token;e.target.disabled=true;try{const s=await api('/api/telegram',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});$('#ip-tg-token').value='';ipTelegramDirty=false;ipTelegramRender(s,true);toast('Telegram 设置已保存，可发送测试通知')}catch(err){toast(err.message,true)}finally{e.target.disabled=false}};
$('#ip-tg-test').onclick=async e=>{e.target.disabled=true;try{const s=await api('/api/telegram/test',{method:'POST'});ipTelegramRender(s);toast('测试通知已发送，未更换 IP')}catch(err){toast(err.message,true)}finally{e.target.disabled=false}};
$('#ip-verify-all').onclick=async e=>{e.target.disabled=true;try{const v=await ipVerificationAction({action:'start'});toast(v.started?'已开始全部核验，日本优先':'已有任务，继续原队列')}catch(err){toast(err.message,true);e.target.disabled=false}};
$('#ip-verify-cancel').onclick=async()=>{try{await ipVerificationAction({action:'cancel'});toast('已停止本轮，当前出口保持')}catch(err){toast(err.message,true)}};
$('#ip-verify-hourly').onchange=async e=>{const hourly=e.target.checked;e.target.disabled=true;try{await ipVerificationAction({action:'schedule',hourly});toast('每小时自动核验已'+(hourly?'开启':'关闭'))}catch(err){e.target.checked=!hourly;toast(err.message,true)}finally{e.target.disabled=false}};
function ipChoiceMode(){const locked=$('#ip-mode').value==='strict';$('#ip-new-rotation').disabled=locked;if(locked)$('#ip-new-rotation').value='0';$('#ip-expected-wrap').hidden=$('#ip-mode').value==='auto';}
$('#ip-mode').onchange=ipChoiceMode;
async function ipChoose(n){
 const actualIP=n.identity.ip||'';
 ipPicked=n;$('#ip-choice-info').textContent=n.country_name+' · '+(n.identity.region||'地区待核验')+' · '+(actualIP?'实际出口 '+actualIP:'实际出口待核验。先试连可获取 IP，或使用自动选择。');
 $('#ip-choice-error').textContent='';$('#ip-expected').value=actualIP;$('#ip-mode').value=actualIP?'preferred':'auto';ipChoiceMode();
 const slot=Number($('#ip-target').value);$('#ip-template-wrap').hidden=slot>0;$('#ip-new-rotation-wrap').hidden=slot>0;if(slot===0)$('#ip-new-rotation').value=$('#ip-mode').value==='strict'?'0':'1440';
 const ibs=(view.direct||[]).concat(view.exits.flatMap(e=>e.inbounds||[]));$('#ip-template').innerHTML='<option value="0">只开出口，不创建节点链接</option>'+ibs.map(i=>'<option value="'+i.id+'">按 '+esc(i.remark||i.protocol)+' :'+i.port+' 复制节点链接</option>').join('');$('#ip-choice').classList.add('open');
}
$('#ip-apply').onclick=async e=>{
 if(!ipPicked)return;
 const slot=Number($('#ip-target').value),mode=$('#ip-mode').value,ip=$('#ip-expected').value.trim(),error=$('#ip-choice-error');
 error.textContent='';
 if(mode!=='auto'&&!ip){error.textContent='请先试连取得实际出口 IP，或选择自动模式。';return;}
 if(ipPicked.active_slot&&ipPicked.active_slot!==slot){error.textContent='这个候选已被出口 '+ipPicked.active_slot+' 使用，请选择其他候选。';return;}
 e.target.disabled=true;
 try{
  await api('/api/ip/select',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({slot,host:ipPicked.host,mode,ip,template_id:Number($('#ip-template').value),rotate_minutes:Number($('#ip-new-rotation').value)})});
  $('#ip-choice').classList.remove('open');uiNavigate('overview');toast('已提交，正在核验候选。最终结果见切换记录。');poll();
 }catch(err){error.textContent=err.message;}finally{e.target.disabled=false;}
};
async function ipMark(ip,mark){await api('/api/ip/marks',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(Object.assign({ip},mark))});await ipLoad(false)}
document.addEventListener('change',async e=>{if(!e.target.dataset.ipRotate)return;const el=e.target;el.disabled=true;try{await api('/api/ip/rotation?slot='+el.dataset.ipRotate+'&minutes='+el.value,{method:'POST'});toast('轮换间隔已保存');poll()}catch(err){toast(err.message,true)}finally{el.disabled=false}});
document.addEventListener('click',async e=>{
 const tokyo=e.target.closest('[data-ip-tokyo]');if(tokyo){tokyo.disabled=true;try{await api('/api/ip/region?slot='+tokyo.dataset.ipTokyo+'&preference=tokyo',{method:'POST'});toast('已设为东京优先，当前连接继续使用');poll()}catch(err){tokyo.disabled=false;toast(err.message,true)}return}
 const open=e.target.closest('[data-ip-open]');if(open){ipOpen(Number(open.dataset.ipOpen));return}
 const hist=e.target.closest('[data-ip-events]');if(hist){$('#ip-history').classList.add('open');$('#ip-history-body').textContent='读取中…';try{const rows=await api('/api/ip/events?slot='+hist.dataset.ipEvents);$('#ip-history-body').innerHTML=rows.map(r=>'<div class="ip-info"><b>'+esc(ipTime(r.time))+'</b> · '+esc(r.country)+'<br>'+esc(r.reason)+'<br>'+esc(r.old_ip||'—')+' → '+esc(r.new_ip||'—')+'</div>').join('')||'暂无切换记录'}catch(err){$('#ip-history-body').textContent=err.message}return}
 const use=e.target.closest('[data-ip-use]');if(use){ipChoose(ipRows.find(n=>n.host===use.dataset.ipUse));return}
 const trial=e.target.closest('[data-ip-trial]');if(trial){trial.disabled=true;try{await api('/api/ip/trial',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({host:trial.dataset.ipTrial})});toast('正在临时试连，完成后会释放位置');poll()}catch(err){toast(err.message,true)}return}
 const star=e.target.closest('[data-ip-star]'),ban=e.target.closest('[data-ip-ban]'),clear=e.target.closest('[data-ip-clear]');if(star||ban||clear){try{if(clear){await ipMark(clear.dataset.ipClear,{favorite:false,blocked:false});return}const row=ipRows.find(n=>n.host===(star?star.dataset.ipStar:ban.dataset.ipBan));const ip=row.identity.ip||row.ip;if(!ip)throw new Error('该节点尚无有效 IP，请先试连');if(ban&&row.active_slot&&!row.blocked)throw new Error('此 IP 正在使用，请先选用其他 IP 或停止该出口');await ipMark(ip,{favorite:star?!row.favorite:row.favorite,blocked:ban?!row.blocked:row.blocked})}catch(err){toast(err.message,true)}return}
});
setInterval(()=>{if($('#ip-browser').classList.contains('open')&&!document.querySelector('#ip-choice.open'))ipLoad(false).catch(()=>{})},10000);
</script>
`
