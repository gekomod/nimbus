package api

import (
 "bufio"
 "fmt"
 "net"
 "strings"
 "testing"
 "time"
)

func TestMailboxUnicodeRoundTrip(t *testing.T){
 for _,name:=range []string{"INBOX","Archiwum 2026","Zażółć gęślą","A&B","Folder/日本語","Folder 📂"}{
  encoded:=imapMailbox(name)
  for _,r:=range encoded{if r>127{t.Fatalf("non ASCII wire name: %s",encoded)}}
  decoded,err:=decodeMailbox(encoded);if err!=nil||decoded!=name{t.Fatalf("%q: %q %v",name,decoded,err)}
 }
 if imapMailbox("A&B")!="A&-B"{t.Fatal("ampersand encoding")}
 if validMailbox("Folder\r\nLOGOUT")||validMailbox(""){t.Fatal("unsafe folder accepted")}
}

func mockIMAP(t *testing.T,response string)*imapConn{
 t.Helper();client,server:=net.Pipe();client.SetDeadline(time.Now().Add(time.Second))
 t.Cleanup(func(){client.Close()})
 go func(){defer server.Close();r:=bufio.NewReader(server);line,err:=r.ReadString('\n');if err!=nil{return};tag:=strings.Fields(line)[0];fmt.Fprint(server,strings.ReplaceAll(response,"TAG",tag))}()
 return &imapConn{conn:client,reader:bufio.NewReader(client)}
}
func TestIMAPRejectsNOEvenWhenTextContainsOK(t *testing.T){
 c:=mockIMAP(t,"TAG NO operation not OK\r\n")
 if _,err:=imapChecked(c,"CREATE Test");err==nil{t.Fatal("NO accepted as OK")}
}
func TestIMAPFolderListAndSpecialUse(t *testing.T){
 response:="* LIST (\\HasNoChildren) \"/\" INBOX\r\n* LIST (\\HasNoChildren \\Trash) \"/\" \"Kosz\"\r\n* LIST (\\HasNoChildren) \"/\" \""+imapMailbox("Zażółć")+"\"\r\nTAG OK List complete\r\n"
 folders,err:=listWebmailFolders(mockIMAP(t,response))
 if err!=nil{t.Fatal(err)};if len(folders)!=3{t.Fatalf("%+v",folders)}
 if !folders[0].Protected||!folders[1].Trash||!folders[1].Protected||folders[2].Name!="Zażółć"{t.Fatalf("%+v",folders)}
}
func TestMailboxValidity(t *testing.T){
 if got:=imapValidity([]string{"* OK [UIDVALIDITY 154] valid","A001 OK selected"});got!=154{t.Fatal(got)}
 if imapValidity([]string{"A001 OK selected"})!=0{t.Fatal("invented validity")}
}
