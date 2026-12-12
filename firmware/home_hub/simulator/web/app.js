const screen = document.querySelector('#screen');
const names = {mixed:'综合示例',limited:'额度耗尽',auth:'需要登录',stale:'旧缓存',stress:'长文本与多模型',empty:'暂无账号'};
const feedbackText = {0:'点屏幕里的 Refresh 或服务图标',1:'等待手机响应…',2:'手机正在查询额度…',3:'正在同步到设备…',4:'刷新成功',5:'需要在手机上重新登录',6:'部分服务刷新失败',7:'网络中断，保留已有数据',8:'手机未连接',9:'请打开手机应用',10:'等待超时，可再次尝试',11:'已收到数据快照'};
let inputQueue = Promise.resolve();
function command(value) {
  inputQueue = inputQueue.catch(()=>{}).then(async()=>{
    const response = await fetch('/api/command',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(value)});
    if(!response.ok) throw new Error('预览连接中断');
  });
  return inputQueue.catch(error=>notice(error.message));
}
function notice(message) { const item=document.querySelector('#notice');item.textContent=message;item.classList.add('visible');clearTimeout(notice.timer);notice.timer=setTimeout(()=>item.classList.remove('visible'),2200); }
document.querySelectorAll('[data-scenario]').forEach(button=>button.addEventListener('click',()=>{
  command({type:'scenario',value:button.dataset.scenario});
  notice(`已切换：${names[button.dataset.scenario]}`);
}));
document.querySelectorAll('[data-key]').forEach(button=>button.addEventListener('click',()=>command({type:'key',value:button.dataset.key})));
document.querySelectorAll('[data-page]').forEach(button=>button.addEventListener('click',()=>command({type:'page',value:button.dataset.page})));
document.querySelector('#cloud').addEventListener('change',event=>command({type:'cloud',online:event.target.checked}));
document.querySelector('#outcome').addEventListener('change',event=>command({type:'outcome',value:event.target.value}));
let pointerDown=false,lastMove=0,pointerId=null;
function position(event) { const box=screen.getBoundingClientRect();return {x:Math.round((event.clientX-box.left)*480/box.width),y:Math.round((event.clientY-box.top)*480/box.height)}; }
screen.addEventListener('pointerdown',event=>{
  if(event.button!==0)return;event.preventDefault();pointerDown=true;pointerId=event.pointerId;screen.setPointerCapture(event.pointerId);screen.focus({preventScroll:true});command({type:'pointer',...position(event),down:true});
});
screen.addEventListener('pointermove',event=>{if(pointerDown&&performance.now()-lastMove>=14){lastMove=performance.now();command({type:'pointer',...position(event),down:true});}});
function release(event){if(!pointerDown)return;pointerDown=false;command({type:'pointer',...position(event),down:false});if(screen.hasPointerCapture(pointerId))screen.releasePointerCapture(pointerId);pointerId=null;}
screen.addEventListener('pointerup',release);screen.addEventListener('pointercancel',release);
screen.addEventListener('wheel',event=>{event.preventDefault();command({type:'wheel',...position(event),pixels:Math.round(Math.max(-180,Math.min(180,event.deltaY*(event.deltaMode===1?18:1))))});},{passive:false});
let frameNumber=-1,fetchingFrame=false;
function frame(number){if(fetchingFrame||number===frameNumber)return;fetchingFrame=true;const image=new Image();image.onload=()=>{screen.src=image.src;frameNumber=number;fetchingFrame=false;};image.onerror=()=>{fetchingFrame=false;};image.src=`/frame.png?frame=${number}`;}
async function poll(){
  try{
    const response=await fetch('/api/state');const state=await response.json();
    const indicator=document.querySelector('#running');indicator.textContent=state.running?'正在预览':'预览已关闭';document.querySelector('#closed').hidden=state.running;
    if(state.frame)frame(state.frame);
    document.querySelector('#count').textContent=`${state.accountCount??0} 个账号`;
    document.querySelectorAll('[data-scenario]').forEach(button=>button.setAttribute('aria-pressed',String(button.dataset.scenario===state.scenario)));
    document.querySelector('#cloud').checked=Boolean(state.cloudOnline);
    document.querySelector('#outcome').value=state.outcome??'success';
    document.querySelector('#feedback').textContent=feedbackText[state.refreshPhase]??state.refresh??'';
  }catch{document.querySelector('#running').textContent='正在连接预览…';}
  setTimeout(poll,100);
}
screen.addEventListener('keydown',event=>{const actions={ArrowLeft:'left',ArrowRight:'right',' ':'lock'};if(actions[event.key]){event.preventDefault();command({type:'key',value:actions[event.key]});}});
poll();
