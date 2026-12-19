package codec

import (
    "bytes"
    "reflect"
    "runtime"
    "strings"
    "testing"
    "unsafe"

    "github.com/cloudwego/frugal/internal/opts"
    "github.com/stretchr/testify/require"
)

type mapStringLeaf struct {
    ID int64 `frugal:"1,default,i64"`
    Text string `frugal:"2,default,string"`
}
type mapByteLeaf struct {
    Data []byte `frugal:"1,default,binary"`
    Flag bool `frugal:"2,default,bool"`
}
type mapInitLeaf struct {
    Text string `frugal:"1,default,string"`
    Myself *mapInitLeaf
}
func (v *mapInitLeaf) InitDefault(){v.Myself=v}

type largeLeafMaps struct{
    ByID map[int32][]*mapStringLeaf `frugal:"1,default,map<i32:list<mapStringLeaf>>"`
    Blobs map[int64][]*mapByteLeaf `frugal:"2,default,map<i64:list<mapByteLeaf>>"`
    Named map[string][]*mapStringLeaf `frugal:"3,default,map<string:list<mapStringLeaf>>"`
    Separate map[string]*mapStringLeaf `frugal:"4,default,map<string:mapStringLeaf>"`
    Short map[int32]*mapByteLeaf `frugal:"5,default,map<i32:mapByteLeaf>"`
    Long map[int64]*mapByteLeaf `frugal:"6,default,map<i64:mapByteLeaf>"`
    Init map[int32][]*mapInitLeaf `frugal:"7,default,map<i32:list<mapInitLeaf>>"`
}

func TestLargeMapChildOwnership(t *testing.T){
    resolve:=func(v any)*decProg{
        t.Helper()
        typ:=reflect.TypeOf(v)
        p,err:=resolveDecoder(rtypeKey(typ),typ,opts.GetDefaultOptions())
        require.NoError(t,err)
        return p
    }
    p:=resolve(mapStringLeaf{})
    q:=resolve(mapByteLeaf{})
    require.True(t,p.canMoveLeaf)
    require.True(t,q.canMoveLeaf)
    require.False(t,resolve(mapInitLeaf{}).canMoveLeaf)
    require.False(t,resolve(largeLeafMaps{}).canMoveLeaf)
    for _,n:=range []int{defaultSlabSize/2,defaultSlabSize/2+1,64<<10}{
        text:=strings.Repeat("i",n)
        a:=mapStringLeaf{ID:47,Text:text}
        b:=mapByteLeaf{Data:bytes.Repeat([]byte{0x7f},n),Flag:true}
        x:=a
        y:=b
        u:=(*mapStringLeaf)(p.isolateLargeChild(unsafe.Pointer(&x)))
        v:=(*mapByteLeaf)(q.isolateLargeChild(unsafe.Pointer(&y)))
        require.Equal(t,&a,u)
        require.Equal(t,&b,v)
        if n>defaultSlabSize/2{
            require.Zero(t,x)
            require.Zero(t,y)
            require.NotSame(t,&x,u)
            require.NotSame(t,&y,v)
        }else{
            require.Same(t,&x,u)
            require.Same(t,&y,v)
        }
        z:=&mapStringLeaf{ID:1,Text:"small"}
        c:=&mapByteLeaf{Data:[]byte("small")}
        self:=&mapInitLeaf{Text:text}
        self.InitDefault()
        in:=largeLeafMaps{
            ByID:map[int32][]*mapStringLeaf{1:{z,&a,z}},
            Blobs:map[int64][]*mapByteLeaf{3:{c},4:{&b},5:{&b,c}},
            Named:map[string][]*mapStringLeaf{"one":{z},"two":{&a}},
            Separate:map[string]*mapStringLeaf{"one":z,"two":&a},
            Short:map[int32]*mapByteLeaf{1:&b,2:c},
            Long:map[int64]*mapByteLeaf{3:c,4:&b},
            Init:map[int32][]*mapInitLeaf{1:{self,self}},
        }
        for _,reuse:=range []bool{false,true}{
            wire,err:=AppendObject(nil,&in)
            require.NoError(t,err)
            var actual largeLeafMaps
            d:=NewReusableDecoder()
            decode:=DecodeObject
            if reuse {decode=d.DecodeObject}
            for j:=0;j<2;j++{
                used,err:=decode(wire,&actual)
                require.NoError(t,err)
                require.Equal(t,len(wire),used)
            }
            for j:=range wire{wire[j]=0}
            runtime.GC()
            require.Equal(t,in,actual)
            for _,item:=range actual.Init[1]{require.Same(t,item,item.Myself)}
            actual.ByID[1][1].Text="changed"
            require.Equal(t,text,actual.Separate["two"].Text)
            actual.Short[1].Data[0]=1
            require.Equal(t,byte(0x7f),actual.Long[4].Data[0])
        }
    }
}
