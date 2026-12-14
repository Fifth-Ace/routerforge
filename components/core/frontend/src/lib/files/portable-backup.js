// RFF transport has a single 1 MiB window in flight. A download window is
// acknowledged only after every block has been written to a real file sink.
export function portableTransfer({url,request,signal,file,sink,progress=()=>{},Socket=WebSocket}) {
  return new Promise((resolve,reject)=>{
    const chunk=16384,windowSize=1048576;
    let ws,settled=false,connected=false,phase='connect',done=0,total=0,sending=false,received=0,writes=Promise.resolve(),ping=null;
    const action=request.action;
    let clock=setTimeout(()=>finish(Error('RFF_CONNECT_TIMEOUT')),25000);
    function finish(err){
      if(settled)return;settled=true;clearTimeout(clock);clearInterval(ping);signal.removeEventListener('abort',cancel);
      if(ws&&ws.readyState<2)ws.close();
      if(err)reject(err);else resolve();
    }
    function cancel(){finish(Error('RFF_CANCELLED'));}
    async function sendNext(){
      if(sending||done>=total)return;
      sending=true;
      const data=new Uint8Array(await file.slice(done,Math.min(done+windowSize,total)).arrayBuffer());
      if(settled)return;
      if(data.byteLength!==Math.min(windowSize,total-done))throw Error('RFF_FILE_CHANGED');
      for(let offset=0;offset<data.length;offset+=chunk)ws.send(data.subarray(offset,offset+chunk));
    }
    if(signal.aborted){cancel();return;}
    signal.addEventListener('abort',cancel,{once:true});
    try{ws=new Socket(url);ws.binaryType='arraybuffer';}catch(e){finish(e);return;}
    ws.onerror=()=>finish(Error('RFF_TRANSPORT_FAILED'));
    ws.onclose=()=>finish(Error('RFF_CONNECTION_CLOSED'));
    ws.onmessage=async({data})=>{try{
      if(settled)return;
      if(typeof data==='string'){
        const m=JSON.parse(data);
        if(m.state==='error')throw Error(m.error||'RFF_REMOTE_ERROR');
        if(m.state==='connected'&&!connected){
          connected=true;clearTimeout(clock);clock=null;
          // Existing SSH WS relay has a 60-second inactivity deadline, including
          // when Restic is preparing an archive or checking the final upload.
          ping=setInterval(()=>{try{if(ws.readyState===1)ws.send('ping');}catch(e){finish(e);}},15000);
          phase=action==='portable-export'?'export':'start';progress(0,0,phase);ws.send(JSON.stringify(request));return;
        }
        if(!connected)throw Error('RFF_PROTOCOL_INVALID');
        if(m.state==='ready'&&action==='portable-import'&&phase==='start'&&m.size===file.size){
          total=m.size;phase='upload';progress(0,total,phase);await sendNext();return;
        }
        if(m.state==='ack'&&phase==='upload'&&sending&&m.size===Math.min(done+windowSize,total)){
          done=m.size;sending=false;progress(done,total,phase);await sendNext();return;
        }
        if(m.state==='meta'&&action==='portable-download'&&phase==='start'&&Number.isSafeInteger(m.size)&&m.size>0){
          total=m.size;phase='download';progress(0,total,phase);return;
        }
        if(m.state==='closed'&&!m.error&&!sending&&(phase==='export'||(total>0&&done===total))){finish();return;}
        throw Error('RFF_PROTOCOL_INVALID');
      }
      if(phase!=='download'||!(data instanceof ArrayBuffer)||data.byteLength!==Math.min(chunk,total-received)||!data.byteLength||received+data.byteLength-done>windowSize)throw Error('RFF_PROTOCOL_INVALID');
      received+=data.byteLength;
      // Queue no more than a window, and send ack only after writes complete.
      writes=writes.then(async()=>{if(settled)return;await sink.write(data);if(settled)return;done+=data.byteLength;progress(done,total,phase);if(done%windowSize===0||done===total)ws.send('ack');}).catch(finish);
    }catch(e){finish(e);}};
  });
}
