"""Embed the Go fixture weights in a self-contained local form."""
import json
from pathlib import Path
here=Path(__file__).resolve().parent
def generate():
    services=json.loads((here/'bench/binding.json').read_text())['services']
    payload=json.dumps({k:services[k] for k in ['Gateway','Feed','Batch']},separators=(',',':')).replace('<',r'\u003c')
    source=(here/'recipe.html.in').read_text()
    if source.count('__SERVICES__')!=1:raise ValueError('service data marker')
    return source.replace('__SERVICES__',payload)
if __name__=='__main__':
    (here/'recipe.html').write_text(generate(),encoding='utf-8')
