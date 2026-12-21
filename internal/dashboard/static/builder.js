"use strict";
(() => {
  const get = id => document.getElementById(id);
  let section = 'general', mode = 'visual';
  const sections = [['general','Загальне'],['seller','Продавець'],['buyer','Покупець'],['items','Позиції'],['additional','Додатково']];
  const parse = () => { try { const x = JSON.parse(get('sample-data').value); return x && typeof x === 'object' && !Array.isArray(x) ? x : null; } catch { return null; } };
  const save = data => { get('sample-data').value = JSON.stringify(data, null, 2); get('sample-data').dispatchEvent(new Event('input')); };
  const el = (tag, text, cls) => { const n = document.createElement(tag); if (text != null) n.textContent = text; if (cls) n.className = cls; return n; };
  const button = (text, fn, cls) => { const b = el('button', text, cls); b.type = 'button'; b.onclick = fn; return b; };
  const metadata = () => { try { return JSON.parse(localStorage.getItem('renderpdf-fields:' + get('slug').value) || '{}'); } catch { return {}; } };
  const pathValue = (data, path) => path.reduce((a, k) => a[k], data);
  function draw() {
    const data = parse(), tabs = get('builder-tabs'), fields = get('builder-fields');
    tabs.replaceChildren(); fields.replaceChildren();
    sections.forEach(([id, label]) => tabs.append(button(label, () => { section = id; draw(); }, section === id ? 'active' : '')));
    if (!data) { fields.append(el('p','JSON має бути об’єктом. Виправте його у Raw JSON.', 'error')); return; }
    const known = ['number','issued','due','currency','seller','buyer','items'];
    let keys = section === 'general' ? Object.keys(data).filter(k => ['number','issued','due','currency'].includes(k)) : section === 'additional' ? Object.keys(data).filter(k => !known.includes(k)) : Object.hasOwn(data, section) ? [section] : [];
    if (!keys.length) fields.append(el('p','Немає полів у цій секції.', 'empty'));
    keys.forEach(k => renderValue(fields, data, [k]));
  }
  function renderValue(container, data, path) {
    const key = path.at(-1), value = pathValue(data,path), full = path.join('.');
    const box = el('div',null,'builder-field');
    const head = el('div',null,'field-head');
    head.append(el('strong',metadata()[full]?.label || key),button(`{{${full}}}`, () => navigator.clipboard.writeText(`{{${full}}}`), 'path-badge'));
    head.append(button('×', () => { if (value && typeof value === 'object' && !confirm(`Видалити ${full} разом із вкладеними даними?`)) return; const parent = pathValue(data,path.slice(0,-1)); if (Array.isArray(parent)) parent.splice(Number(key),1); else delete parent[key]; save(data); draw(); }, 'remove-field'));
    box.append(head);
    const arrayParent = path.length > 1 && Array.isArray(pathValue(data,path.slice(0,-1)));
    if (arrayParent) { const parent=pathValue(data,path.slice(0,-1)), index=Number(key); box.draggable=true; box.classList.add('draggable'); const handle=el('span','⋮⋮','drag-handle'); handle.title='Перетягніть для зміни порядку'; head.prepend(handle); box.ondragstart=e=>{e.dataTransfer.setData('text/plain',String(index));e.stopPropagation();}; box.ondragover=e=>e.preventDefault(); box.ondrop=e=>{e.preventDefault();e.stopPropagation();const from=Number(e.dataTransfer.getData('text/plain'));if(Number.isInteger(from)&&from>=0&&from<parent.length){parent.splice(index,0,parent.splice(from,1)[0]);save(data);draw();}}; }

    if (value && typeof value === 'object') {
      const inner = el('div',null,Array.isArray(value) ? 'array-fields' : 'object-fields');
      Object.keys(value).forEach(k => renderValue(inner,data,[...path,k]));
      if (Array.isArray(value)) {
        inner.append(button('+ Add Item', () => { value.push(key === 'items' ? {description:'',quantity:1,unit_price_cents:0,vat_rate:20} : {}); save(data); draw(); }, 'secondary'));
        if (key === 'items') {
          let subtotal = 0, taxes = {}; value.forEach(item => { const amount = Math.round((Number(item.quantity)||0)*(Number(item.unit_price_cents)||0))/100; subtotal += amount; const rate = Number(item.vat_rate)||0; taxes[rate] = (taxes[rate]||0)+Math.round(amount*rate)/100; });
          const tax = Object.values(taxes).reduce((a,b)=>a+b,0);
          inner.append(el('div',`Subtotal  ${subtotal.toFixed(2)}   ·   ${Object.entries(taxes).map(([r,v])=>`VAT ${r}% ${v.toFixed(2)}`).join('  ·  ')}   ·   TOTAL ${(subtotal+tax).toFixed(2)} ${data.currency || ''}`,'totals'));
        }
      } else inner.append(button('+ Додати поле', () => add(path), 'secondary'));
      box.append(inner);
      if (arrayParent && path[0] === 'items') { const amount=el('div',`Сума рядка: ${(Math.round((Number(value.quantity)||0)*(Number(value.unit_price_cents)||0))/100).toFixed(2)}`,'row-total'); box.append(amount); }
      if (Array.isArray(pathValue(data,path.slice(0,-1)))) {
        const parent = pathValue(data,path.slice(0,-1)), index = Number(key);
        box.append(button('↑',()=>{if(index>0){[parent[index-1],parent[index]]=[parent[index],parent[index-1]];save(data);draw();}}),button('↓',()=>{if(index<parent.length-1){[parent[index+1],parent[index]]=[parent[index],parent[index+1]];save(data);draw();}}),button('Duplicate',()=>{parent.splice(index+1,0,structuredClone(value));save(data);draw();}));
      }
    } else {
      let input;
      if (key === 'currency' || key === 'vat_rate') { input = el('select'); (key === 'currency' ? ['UAH','EUR','USD'] : [0,7,20]).forEach(v=>{ const option = el('option',key === 'vat_rate' ? `${v}%` : v); option.value=v; input.append(option); }); if (![...input.options].some(o=>o.value===String(value))) { const option=el('option',String(value)); option.value=value; input.append(option); } }
      else if (key === 'notes') input = el('textarea');
      else { input = el('input'); input.type = typeof value === 'boolean' ? 'checkbox' : typeof value === 'number' ? 'number' : (['issued','due'].includes(key) || metadata()[full]?.type === 'date') ? 'date' : 'text'; if (key === 'unit_price_cents') input.step='0.01'; }
      if (typeof value === 'boolean') input.checked=value; else input.value = key === 'unit_price_cents' ? Number(value)/100 : input.type === 'date' && /^\d{2}\.\d{2}\.\d{4}$/.test(value) ? value.split('.').reverse().join('-') : value ?? '';
      input.oninput = () => { const parent=pathValue(data,path.slice(0,-1)); parent[key] = typeof value === 'boolean' ? input.checked : typeof value === 'number' ? (key === 'unit_price_cents' ? Math.round(Number(input.value)*100) : Number(input.value)) : input.type === 'date' && ['issued','due'].includes(key) && input.value ? input.value.split('-').reverse().join('.') : input.value; save(data); if(key === 'qr_text') { clearTimeout(input.qrTimer); input.qrTimer=setTimeout(()=>updateQR(input.value,box),300); } if (path.includes('items')) { const row=box.closest('.draggable'); if(row){const item=pathValue(data,path.slice(0,2)); const total=row.querySelector('.row-total'); if(total) total.textContent=`Сума рядка: ${(Math.round((Number(item.quantity)||0)*(Number(item.unit_price_cents)||0))/100).toFixed(2)}`;} const totals = document.querySelector('.totals'); if (totals) { let sub=0, taxes={}; data.items.forEach(i=>{const n=Math.round((Number(i.quantity)||0)*(Number(i.unit_price_cents)||0))/100;sub+=n;const r=Number(i.vat_rate)||0;taxes[r]=(taxes[r]||0)+Math.round(n*r)/100;}); totals.textContent=`Subtotal ${sub.toFixed(2)} · ${Object.entries(taxes).map(([r,v])=>`VAT ${r}% ${v.toFixed(2)}`).join(' · ')} · TOTAL ${(sub+Object.values(taxes).reduce((a,b)=>a+b,0)).toFixed(2)} ${data.currency||''}`; } } };
      box.append(input); if(key === 'qr_text') updateQR(input.value, box); if(key === 'quantity') { const step=el('div',null,'stepper'); step.append(button('−',()=>{input.stepDown();input.dispatchEvent(new Event('input'));}),button('+',()=>{input.stepUp();input.dispatchEvent(new Event('input'));})); box.append(step); }
    }
    container.append(box);
  }
  async function updateQR(value, box) { const old=box.querySelector('.qr-preview'); if(old) { if(old.dataset.url) URL.revokeObjectURL(old.dataset.url); old.remove(); } if(!value)return; try { const response=await request('/api/v1/qr-preview',{method:'POST',body:{text:value}}); const blob=await response.blob(); if (!box.isConnected || box.querySelector('input')?.value !== value) return; const img=el('img',null,'qr-preview'); img.alt='QR preview'; img.dataset.url=URL.createObjectURL(blob); img.src=img.dataset.url; box.append(img); } catch (_) {} }
  let addPath=[];
  function add(path) { addPath=path; get('field-dialog-form').reset(); get('field-error').textContent=''; get('field-dialog').showModal(); }
  get('field-cancel').onclick=()=>get('field-dialog').close();
  get('field-dialog-form').onsubmit=e=>{ e.preventDefault(); const data=parse(); if(!data)return; const parent=pathValue(data,addPath), key=get('field-key').value, label=get('field-label').value.trim(), type=get('field-type').value, def=get('field-default').value; if(!/^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$/.test(key)||!label||Object.hasOwn(parent,key)){get('field-error').textContent='Некоректний або наявний ключ.';return;} let value=type==='group'?{}:type==='table'?[]:type==='boolean'?def.toLowerCase()==='true':['number','currency'].includes(type)?Number(def||0):def; if(typeof value==='number'&&!Number.isFinite(value)){get('field-error').textContent='Некоректне число.';return;} parent[key]=value; const meta=metadata();meta[[...addPath,key].join('.')]={label,type};localStorage.setItem('renderpdf-fields:'+get('slug').value,JSON.stringify(meta));save(data);get('field-dialog').close();draw(); };
  get('add-field').onclick=()=>add(['seller','buyer'].includes(section)&&parse()?.[section]&&typeof parse()[section]==='object' ? [section] : []);
  get('copy-json').onclick=()=>navigator.clipboard.writeText(get('sample-data').value);
  document.querySelectorAll('[data-mode]').forEach(b=>b.onclick=()=>{mode=b.dataset.mode; document.querySelectorAll('[data-mode]').forEach(x=>x.classList.toggle('active',x===b)); get('visual-builder').hidden=mode!=='visual'; document.querySelector('.edit-grid').dataset.mode=mode;});
  get('sample-data').addEventListener('input',()=>{if(mode==='json') draw();});
  window.refreshBuilder=draw; document.querySelector('.edit-grid').dataset.mode='visual'; draw();
})();
