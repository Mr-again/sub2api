import {expect,it} from 'vitest'
import {costRows,type Inputs} from './modelCosts'
function input(values:number[]):Inputs{
 const ts=(i:number)=>new Date(Date.now()-(values.length-i)*21600000).toISOString()
 return {accounts:[],totals:[{account_id:4,model:'a',units:12,billed:5,unpriced:false,tokens:1,inputs:1,reads:1,writes:1,outputs:1,sale:.2,cache_ratio:.05,output_ratio:5,write_ratio:null}],samples:values.map((a,i)=>({account_id:4,kind:'1',pct:1,starts:ts(i),ends:ts(i),amounts:{a}}))}
}
it('filters outliers, respects selected accounts and calibration period',()=>{
 const d=input([3,3,3,3,3,.1])
 const r=costRows(d,[4])[0]
 expect(r.excluded).toBe(1)
 expect(r.range).toBeTruthy()
 expect(r.input).toBeCloseTo(200*12/52/300)
 expect(costRows(d,[])).toHaveLength(0)
 expect(costRows(d,[4],1)[0].range).toBeNull()
})
it('restarts after persistent drift',()=>{
 const r=costRows(input([3,3,3,3,3,3,1,1,1]),[4])[0]
 expect(r.change).toBeTruthy()
 expect(r.n).toBe(3)
})
it('subtracts calibrated mixed usage',()=>{
 const d=input([2,2])
 const steps=d.samples!
 d.samples=[...Array.from({length:20},()=>({...steps[0],kind:'5',pct:5,amounts:{b:10}})),...steps.map(s=>({...s,amounts:{a:2,b:1}}))]
 expect(costRows(d,[4])[0].input).toBeCloseTo(.25*200*12/52/100)
})
it('weights historical component sales by tokens and respects the selected accounts',()=>{
 const d=input([3,3,3])
 const first=d.totals![0]
 first.cache_sale=.02
 first.output_sale=2
 d.totals!.push({...first, account_id:6, reads:3, cache_sale:.01, outputs:4,output_sale:1})
 const r=costRows(d,[4,6])[0]
 expect(r.cacheSale).toBeCloseTo(.0125)
 expect(r.outputSale).toBeCloseTo(1.2)
 expect(r.writeSale).toBeNull()
 expect(costRows(d,[4])[0].cacheSale).toBe(.02)
})
