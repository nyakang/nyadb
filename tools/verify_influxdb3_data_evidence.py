"""Verify native data pages against direct database reads and original receipts."""
import base64,json
from decimal import Decimal

def cell(value):
 kind=value['kind'];text=value.get('text','')
 return {'null':lambda:None,'text':lambda:text,'integer':lambda:int(text),'decimal':lambda:Decimal(text),'boolean':lambda:text=='true','json':lambda:json.loads(text,parse_float=Decimal)}[kind]()

def verify_data(out,direct):
 for mode in ['http','anonymous','tls']:
  data=json.loads((out/('native149-data-'+mode+'.json')).read_text())
  for key in ['first','second','empty','quoted']:
   page=data[key];native=json.loads(page['NativeReadJSON']);receipt=native['Query'];request=json.loads(base64.b64decode(receipt['Request']))
   assert native['Object']==page['Object']and native['Object']['Catalog']=='data149'and native['Object']['Schema']=='iox'and native['Object']['ProfileID']==149
   assert 'FROM "iox".'in page['QuerySQL']
   assert request=={'db':'data149','q':page['QuerySQL'],'format':'json'}and receipt['Status']==200 and receipt['ResponseComplete']
   original=json.loads(base64.b64decode(receipt['Body']),parse_float=Decimal);fresh=direct(mode,'data149',page['QuerySQL']);assert original==fresh
   rows=original[:page['Limit']];assert len(page['Rows']or[])==len(rows)and page['HasMore']==(len(original)>page['Limit'])
   for projected,row in zip(page['Rows']or[],rows):
    for name,value in zip(page['Columns'],projected):
     original_value=row.get(name)
     if value['Truncated']:assert value['Text']==original_value[:1024]
     else:assert cell(value['Value'])==original_value
   assert not page['Editable']and page['LiveRead']and not page['StableOrder']
   meta=json.loads(base64.b64decode(native['Metadata']['Body']));assert page['Columns']==[c['column_name']for c in meta]
  assert len(data['first']['Rows'])==1 and len(data['second']['Rows'])==2 and not data['empty']['Rows']
  assert data['chunk']['Text']=='猫😀'*512 and data['chunk']['TotalUnits']==2400
  assert data['full']['Values']['note']['Text']=='猫😀'*1200
  count=data['count'];assert count['Value']==3
  receipt=json.loads(count['NativeJSON'])['Count'];assert json.loads(base64.b64decode(receipt['Body']))==[{'_nyadb_count':3}]
 cancel=json.loads((out/'native149-cancel.json').read_text());assert cancel['count']['Value']==1 and cancel['original_reader_acknowledged']and cancel['failed_page_not_replayed']
 fault=json.loads((out/'fault149-page.json').read_text());assert fault['forward_count']==1 and fault['original_status']==200 and fault['original_read_completed']
 return {'modes':3,'direct_native_pages_match':True,'declared_null_and_empty_schema':True,'captured_bounded_fields':True,'time_not_unique':True,'original_page_cancellation':True,'native_desktop':False,'public_provider':False}
