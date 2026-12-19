"""Measure read, application edit and rewrite with an existing ReusableDecoder."""
from create import *

def instrument(target):
    f=target/'tests/synthetic_mix_test.go'
    s=f.read_text()
    substitutions=[
        ('f.edited = len(w)','''f.edited = len(w)
        simEdit(target.v)
        if !reflect.DeepEqual(target.v,owned) {
            return fmt.Errorf("edit mismatch with reuse")
        }
        if err:=simCheckWrite(f,target.v,f.edited);err!=nil{return err}'''),
        ('if op == "Encode" || op == "EditWrite" {','if op == "Encode" || op == "EditWrite" || op=="ReuseEdit" {'),
        ('if op == "Reuse" {','if op == "Reuse" || op=="ReuseEdit" {'),
        ('case "Reuse":','case "Reuse","ReuseEdit":'),
        ('return n\n\tdefault:\n\t\tpanic("unknown operation " + op)','''if op=="ReuseEdit" {
            simEdit(r.v)
            n+=w.encode(r.v,f.edited)
        }
        return n
    default:
        panic("unknown operation " + op)'''),
    ]
    for start,end in substitutions:
        if s.count(start)!=1:raise ValueError((s.count(start),start))
        s=s.replace(start,end)
    f.write_text(s)
    subprocess.run(['gofmt','-w',f],check=True)
if __name__=='__main__':
    for choice in sys.argv[1:]:
        name,alias=choice.split(':')
        if not name.isidentifier() or not alias.isidentifier():raise ValueError(choice)
        shutil.copytree(d/alias,d/name)
        instrument(d/name)
        build(name)

