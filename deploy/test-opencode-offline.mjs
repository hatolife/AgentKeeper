// 実CLIとブリッジを外部通信のない環境で検証する。模擬モデルは固定応答のみを返す。
import assert from "node:assert/strict";
import { spawn, execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";
import { tmpdir } from "node:os";

const root = mkdtempSync(join(tmpdir(), "ak-opencode-"));
const workspace = join(root, "workspace");
mkdirSync(workspace);
execFileSync("git", ["init", "-q", workspace]);
const messages = [];
const first = { outcome: "continue", report: "first fixture", recommendation: "continue", progress: true };
const second = { outcome: "reported_complete", report: "second fixture", recommendation: "review", progress: true };
const review = { action: "accept", instruction: "", reason: "fixture review" };
const workerSchema = { type: "object", additionalProperties: false, properties: { outcome: {type:"string",enum:["continue","decision_required","reported_complete","blocked","human_required","retry"]}, report:{type:"string"}, recommendation:{type:"string"}, progress:{type:"boolean"} }, required:["outcome","report","recommendation","progress"] };
const supervisorSchema = { type: "object", additionalProperties: false, properties: {action:{type:"string",enum:["proceed","accept","defer","ask_human"]},instruction:{type:"string"},reason:{type:"string"}},required:["action","instruction","reason"] };
const server = createServer(async (req, res) => {
	try {
		if (req.method === "GET" && req.url === "/v1/models") {
			res.setHeader("Content-Type","application/json");
			res.end(JSON.stringify({object:"list",data:[{id:"fixture",object:"model",owned_by:"test"}]}));
			return;
		}
		if (req.method !== "POST" || req.url !== "/v1/chat/completions") { res.writeHead(404); res.end(); return; }
		const chunks = [];
		for await (const chunk of req) chunks.push(chunk);
		const body = JSON.parse(Buffer.concat(chunks).toString());
		assert.equal(body.model, "fixture");
		const history = body.messages ?? [];
		const users = history.filter(m => m.role === "user").map(m => typeof m.content === "string" ? m.content : JSON.stringify(m.content));
		const last = users.at(-1) ?? "";
		messages.push({first:last.includes("AK_FIRST_TURN"),second:last.includes("AK_SECOND_TURN"),review:last.includes("AK_REVIEW_TURN"),history:users.some(s => s.includes("AK_FIRST_TURN")),structured:last.includes("Return exactly one final JSON object")});
		const selected = last.includes("Return exactly one final JSON object") ? last.includes("AK_SECOND_TURN") ? second : last.includes("AK_REVIEW_TURN") ? review : first : null;
		const text = selected ? JSON.stringify(selected) : "Fixture";
		const common = {id:"chatcmpl-fixture",created:Math.floor(Date.now()/1000),model:"fixture"};
		if (body.stream) {
			res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-cache"});
			for (const choices of [[{index:0,delta:{role:"assistant",content:text},finish_reason:null}],[{index:0,delta:{},finish_reason:"stop"}]]) {
				res.write("data: "+JSON.stringify({...common,object:"chat.completion.chunk",choices})+"\n\n");
			}
			res.write("data: "+JSON.stringify({...common,object:"chat.completion.chunk",choices:[],usage:{prompt_tokens:100,completion_tokens:20,total_tokens:120}})+"\n\n");
			res.end("data: [DONE]\n\n");
		} else {
			res.setHeader("Content-Type","application/json");
			res.end(JSON.stringify({...common,object:"chat.completion",choices:[{index:0,message:{role:"assistant",content:text},finish_reason:"stop"}],usage:{prompt_tokens:100,completion_tokens:20,total_tokens:120}}));
		}
	} catch (err) { console.error("fixture error:",err); res.writeHead(500); res.end(); }
});
await new Promise(resolve=>server.listen(0,"127.0.0.1",resolve));
const port=server.address().port;
function environment(role) {
	const home=join(root,role);
	const config=join(home,"config","opencode");
	mkdirSync(config,{recursive:true});
	const template=JSON.parse(readFileSync("/ak-config/"+role+".example.json","utf8").replaceAll("REPLACE_WITH_APPROVED_PROVIDER","fixture").replaceAll("REPLACE_WITH_APPROVED_MODEL","fixture"));
	template.providers={fixture:{name:"Test fixture",package:"@opencode/ai/providers/openai-compatible",settings:{baseURL:"http://127.0.0.1:"+port+"/v1",apiKey:"not-a-secret"},models:{fixture:{name:"Fixture"}}}};
	template.snapshots=false;
	writeFileSync(join(config,"opencode.json"),JSON.stringify(template));
	return {PATH:"/opt/ak/node_modules/.bin:/usr/local/bin:/usr/bin:/bin",HOME:home,XDG_CONFIG_HOME:join(home,"config"),XDG_DATA_HOME:join(home,"data"),XDG_STATE_HOME:join(home,"state"),XDG_CACHE_HOME:join(home,"cache"),LANG:"C.UTF-8"};
}
function invoke(bin,args,env,input,timeout=90000) {
	return new Promise((resolve,reject)=>{
		const child=spawn(bin,args,{cwd:workspace,env,stdio:["pipe","pipe","pipe"]});
		let stdout="",stderr="";
		const timer=setTimeout(()=>{child.kill("SIGKILL");reject(new Error("CLI timeout"));},timeout);
		child.stdout.on("data",d=>{stdout+=d;if(stdout.length>2**20)child.kill("SIGKILL");});
		child.stderr.on("data",d=>{stderr+=d;if(stderr.length>2**20)child.kill("SIGKILL");});
		child.on("error",e=>{clearTimeout(timer);reject(e);});
		child.on("close",code=>{clearTimeout(timer);resolve({code,stdout,stderr});});
		child.stdin.on("error",()=>{});
		child.stdin.end(input);
	});
}
async function turn(role,env,prompt,session="") {
	const schema=role==="worker"?workerSchema:supervisorSchema;
	const req={version:1,role,workspace,session_id:session,provider:"fixture",model:"fixture",prompt,schema};
	const r=await invoke("/opt/ak/bridge",[],env,JSON.stringify(req));
	if(r.code!==0){
		console.error("bridge failed:",r.code,r.stderr.slice(-4000),r.stdout.slice(-4000));
		const diag=await invoke("opencode",["run","--standalone","--format","json","--agent","agentkeeper-"+role,"--model","fixture/fixture"],env,prompt+"\nReturn exactly one final JSON object matching this schema.\n"+JSON.stringify(schema),30000);
		console.error("raw CLI diagnostic:",diag.code,diag.stderr.slice(-4000),diag.stdout.slice(-8000));
	}
	assert.equal(r.code,0);
	const events=r.stdout.trim().split("\n").map(JSON.parse);
	const id=events.find(e=>e.type==="session")?.session_id;
	assert.match(id,/^ses_/);
	if(session)assert.equal(id,session);
	const result=events.at(-1);
	assert.equal(result.type,"result");
	return {id,result:result.message};
}
try {
	const wenv=environment("worker"),senv=environment("supervisor");
	const a=await turn("worker",wenv,"AK_FIRST_TURN");
	assert.deepEqual(a.result,first);
	const b=await turn("worker",wenv,"AK_SECOND_TURN",a.id);
	assert.deepEqual(b.result,second);
	const c=await turn("supervisor",senv,"AK_REVIEW_TURN");
	assert.deepEqual(c.result,review);
	assert.notEqual(c.id,a.id);
	assert(messages.some(m=>m.second&&m.history&&m.structured),"second turn did not include first turn context");
	console.log("PASS: real OpenCode CLI, local fixture, explicit session resume and separate supervisor.");
} finally {
	console.log("Fixture request summary:",JSON.stringify(messages));
	server.closeAllConnections();
	server.close();
}
