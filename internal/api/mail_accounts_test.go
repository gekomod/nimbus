package api

import (
 "strings"
 "testing"
)

func TestNimbusDovecotVersions(t *testing.T) {
 for _,version:=range []string{"2.3.21","2.4.1 (build)"}{
  auth,mail,err:=dovecotNimbusConfig(version,111,115)
  if err!=nil{t.Fatal(err)}
  if !strings.Contains(auth,"/etc/dovecot/users")||!strings.Contains(auth,"/var/mail/vhosts/"){t.Fatal("missing account source or home")}
  if !strings.Contains(mail,"Maildir"){t.Fatal("missing Maildir")}
  if strings.HasPrefix(version,"2.3")&&strings.Contains(auth,"%{"){t.Fatal("2.4 syntax used with 2.3")}
  if strings.HasPrefix(version,"2.4")&&strings.Contains(auth,"args ="){t.Fatal("2.3 syntax used with 2.4")}
 }
 if _,_,err:=dovecotNimbusConfig("3.0",111,115);err==nil{t.Fatal("unsupported version accepted")}
}

func TestIMAPCredentialsAlwaysQuoted(t *testing.T) {
 for _,value:=range []string{"secret)123","secret{123","a b","x\\y","a\"b","", "user@example.com"}{
  want:="\""+strings.ReplaceAll(strings.ReplaceAll(value,"\\","\\\\"),"\"","\\\"")+"\""
  if got:=imapQuote(value);got!=want{t.Fatalf("%q: got %q want %q",value,got,want)}
 }
 if _,err:=connectIMAP("user@example.com","x\r\nLOGOUT");err==nil{t.Fatal("accepted CRLF")}
}
