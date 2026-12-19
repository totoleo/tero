"""Hold every row's optional flags and each message's encoded length fixed."""
from create import *
SPLIT = """
// Only redistribute the existing labels. All non-nil rows get a non-nil
// slice, even those with zero labels. Use a private RNG so the rest of
// the batch remains identical, including evolution and key selection.
func simVaryTags(list *ArchListOfPtrStructs) {
    var rows []*ArchListItem
    var tags []string
    for _,row:=range list.Items {
        if row.Tags==nil { continue }
        if len(row.Tags)!=3 {panic("expected three tags")}
        rows=append(rows,row)
        tags=append(tags,row.Tags...)
    }
    if len(rows)<2 {return}
    var sizes []int
    for n:=len(rows); n>0; {
        var group []int
        switch {
        case n>=6 && n!=7: group=[]int{0,1,2,2,5,8}
        case n==3 || n==5 || n==7: group=[]int{0,1,8}
        case n>=2: group=[]int{2,4}
        default: panic("unpaired row")
        }
        sizes=append(sizes,group...)
        n-=len(group)
    }
    r:=rand.New(rand.NewSource(rows[0].ID+8129))
    r.Shuffle(len(sizes),func(i,j int){ sizes[i],sizes[j]=sizes[j],sizes[i] })
    for i,row:=range rows{
        row.Tags=make([]string,sizes[i])
        copy(row.Tags,tags[:sizes[i]])
        tags=tags[sizes[i]:]
    }
    if len(tags)!=0 {panic("lost labels")}
}
"""
def vary(name,src):
    if (d/name).exists():raise RuntimeError("Use a new build name: "+name)
    shutil.copytree(d/src,d/name)
    f=d/name/'tests/synthetic_data_test.go'
    go=f.read_text()
    line="obj := simObject(kind, mode, r)"
    assert go.count(line)==1
    f.write_text(go.replace(line,line+"""
        if list, ok := obj.(*ArchListOfPtrStructs); ok {
            before,err:=freflect.Append(nil,list)
            if err!=nil { return nil,err }
            simVaryTags(list)
            after,err:=freflect.Append(nil,list)
            if err!=nil { return nil,err }
            if len(before)!=len(after) {panic("wire length changed")}
        }
    """)+SPLIT)
    subprocess.run(['gofmt','-w',f],check=True)
    build(name)
if __name__=='__main__':
    for pair in sys.argv[1:]:
        vary(*pair.split(':'))
