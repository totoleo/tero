"""Verify local document links and reject external resources in the standalone reports."""
import re
from pathlib import Path
from html.parser import HTMLParser
from urllib.parse import unquote,urlsplit

root=Path(__file__).resolve().parent
def check(page,target):
    url=urlsplit(target)
    if url.scheme or url.netloc:
        if page.suffix=='.html':raise ValueError(('external reference',target))
        return
    if not url.path:return
    f=(page.parent/unquote(url.path)).resolve()
    if root not in f.parents or not f.exists():raise ValueError((page,target))

class Resources(HTMLParser):
    def __init__(self,page):
        super().__init__()
        self.page=page
        self.ids=set()
        self.anchors=set()
    def handle_starttag(self,tag,attrs):
        for key,value in attrs:
            if key in ['src','href','action','poster']:check(self.page,value)
            if key=='href' and value.startswith('#'):self.anchors.add(unquote(value[1:]))
            if key=='id':
                if value in self.ids:raise ValueError((self.page,value))
                self.ids.add(value)
            if key.startswith('on'):raise ValueError((self.page,key))

def main():
    pages=sorted(root.rglob('*.md'))
    n=0
    for page in pages:
        for link in re.findall(r'\[[^\]\n]*\]\(([^\s)]+)\)',page.read_text()):
            check(page,link)
            n+=1
    for page in (root/'analysis.html',root/'recipe.html',root/'example/result.html'):
        parser=Resources(page)
        parser.feed(page.read_text())
        parser.close()
        broken=parser.anchors-parser.ids
        if broken:raise ValueError((page,sorted(broken)))
    print('Verified',n,'links in',len(pages),'documents and three standalone HTML pages.')
if __name__=='__main__':main()
