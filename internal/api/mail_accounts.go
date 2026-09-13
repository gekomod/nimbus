package api

import (
 "context"
 "fmt"
 "net/http"
 "os"
 "os/exec"
 "path/filepath"
 "regexp"
 "strconv"
 "strings"
 "sync"
 "time"
)

var mailAccountMu sync.Mutex
var mailboxAddress = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]*@[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?\.[a-z]{2,63}$`)

func mailRun(name string,args ...string)(string,error){
 ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second);defer cancel()
 out,err:=exec.CommandContext(ctx,name,args...).CombinedOutput()
 if err!=nil{return string(out),fmt.Errorf("%s: %s (%v)",name,strings.TrimSpace(string(out)),err)}
 return strings.TrimSpace(string(out)),nil
}
func mailOwner()(int,int,error){
 u,err:=mailRun("id","-u","dovecot");if err!=nil{return 0,0,err}
 g,err:=mailRun("id","-g","dovecot");if err!=nil{return 0,0,err}
 uid,e1:=strconv.Atoi(u);gid,e2:=strconv.Atoi(g)
 if e1!=nil||e2!=nil||uid<100||gid<1{return 0,0,fmt.Errorf("Nieprawidłowy UID/GID użytkownika dovecot")}
 return uid,gid,nil
}
// Private atomic password file; preserve per-user fields when changing passwords.
func writeMailUsers(data []byte)error{
 _,gid,err:=mailOwner();if err!=nil{return err}
 f,err:=os.CreateTemp("/etc/dovecot",".nimbus-users-*");if err!=nil{return err}
 defer os.Remove(f.Name())
 if err=f.Chown(0,gid);err==nil{err=f.Chmod(0640)}
 if err==nil{_,err=f.Write(data)};if err==nil{err=f.Sync()}
 closeErr:=f.Close();if err!=nil{return err};if closeErr!=nil{return closeErr}
 return os.Rename(f.Name(),"/etc/dovecot/users")
}
func prepareNimbusMailbox(addr string)error{
 if !mailboxAddress.MatchString(addr)||strings.Contains(addr,".."){return fmt.Errorf("Nieprawidłowy adres skrzynki")}
 uid,gid,err:=mailOwner();if err!=nil{return err}
 parts:=strings.SplitN(addr,"@",2)
 home:=filepath.Join("/var/mail/vhosts",parts[1],parts[0])
 // Never traverse symlinks while assigning mailbox ownership.
 for _,dir:=range []string{"/var/mail/vhosts",filepath.Dir(home),home,home+"/Maildir",home+"/Maildir/cur",home+"/Maildir/new",home+"/Maildir/tmp"}{
  info,e:=os.Lstat(dir)
  if e==nil&&(!info.IsDir()||info.Mode()&os.ModeSymlink!=0){return fmt.Errorf("Katalog skrzynki nie jest zwykłym katalogiem: %s",dir)}
  if e!=nil&&!os.IsNotExist(e){return e}
  if e!=nil {if e=os.MkdirAll(dir,0750);e!=nil{return e}}
  if e=os.Chown(dir,uid,gid);e!=nil{return e}
 }
 return filepath.Walk(home+"/Maildir",func(path string,info os.FileInfo,e error)error{
  if e!=nil{return e};if info.Mode()&os.ModeSymlink!=0{return fmt.Errorf("Dowiązanie w Maildir wymaga ręcznej kontroli: %s",path)}
  return os.Chown(path,uid,gid)
 })
}

func dovecotNimbusConfig(version string,uid,gid int)(string,string,error){
 owner:=fmt.Sprintf("uid=%d gid=%d",uid,gid)
 if strings.HasPrefix(version,"2.3."){
  auth:="# Nimbus managed mail v2\npassdb {\n driver = passwd-file\n args = username_format=%Lu /etc/dovecot/users\n}\nuserdb {\n driver = static\n args = "+owner+" home=/var/mail/vhosts/%d/%n\n}\n"
  return auth,"# Nimbus managed mail v2\nauth_username_format = %Lu\nmail_location = maildir:~/Maildir\nfirst_valid_uid = 100\n",nil
 }
 if strings.HasPrefix(version,"2.4."){
  auth:=fmt.Sprintf("# Nimbus managed mail v2\npassdb passwd-file {\n passwd_file_path = /etc/dovecot/users\n}\nuserdb static {\n fields {\n uid = %d\n gid = %d\n home = /var/mail/vhosts/%%{user | domain}/%%{user | username}\n }\n}\n",uid,gid)
  return auth,"# Nimbus managed mail v2\nauth_username_format = %{user | lower}\nmail_driver = maildir\nmail_path = ~/Maildir\nfirst_valid_uid = 100\n",nil
 }
 return "","",fmt.Errorf("Nieobsługiwana wersja Dovecot: %s. Obsługiwane: 2.3 i 2.4",version)
}

// Backup each edited configuration and restore it if validation or restart fails.
func setupNimbusMail()(err error){
 version,err:=mailRun("dovecot","--version");if err!=nil{return err}
 uid,gid,err:=mailOwner();if err!=nil{return err}
 auth,mail,err:=dovecotNimbusConfig(version,uid,gid);if err!=nil{return err}
 mainPath:="/etc/dovecot/conf.d/10-auth.conf"
 old,err:=os.ReadFile(mainPath);if err!=nil{return err}
 lines:=strings.Split(string(old),"\n");included:=false
 for i,line:=range lines{
  t:=strings.TrimSpace(line)
  if t=="!include auth-system.conf.ext"{lines[i]="#"+line}
  if t=="#!include auth-passwdfile.conf.ext"||t=="!include auth-passwdfile.conf.ext"{lines[i]="!include auth-passwdfile.conf.ext";included=true}
 }
 if !included{lines=append(lines,"!include auth-passwdfile.conf.ext")}
 changes:=map[string][]byte{
  mainPath:[]byte(strings.Join(lines,"\n")),
  "/etc/dovecot/conf.d/auth-passwdfile.conf.ext":[]byte(auth),
  "/etc/dovecot/conf.d/99-nimbus-auth.conf":[]byte(mail),
 }
 // Remove only directives emitted by the old Nimbus installer, not unrelated mail settings.
 oldMail,err:=os.ReadFile("/etc/dovecot/conf.d/10-mail.conf");if err!=nil{return err}
 if i:=strings.Index(string(oldMail),"# Nimbus NAS mail_path");i>=0{
  text:=string(oldMail);tail:=strings.Split(text[i:],"\n");kept:=[]string{}
  for _,l:=range tail {t:=strings.TrimSpace(l);if t=="# Nimbus NAS mail_path"||t=="mail_driver = maildir"||t=="first_valid_uid = 100"||strings.HasPrefix(t,"mail_path = /var/mail/vhosts/")||strings.HasPrefix(t,"mail_inbox_path = /var/mail/vhosts/"){continue};kept=append(kept,l)}
  changes["/etc/dovecot/conf.d/10-mail.conf"]=[]byte(text[:i]+strings.Join(kept,"\n"))
 }
 backup:=map[string][]byte{};existed:=map[string]bool{};applied:=[]string{};restartAttempted:=false
 stamp:=time.Now().UTC().Format("20060102T150405.000000000")
 for path:=range changes{
  b,e:=os.ReadFile(path);if e!=nil&&!os.IsNotExist(e){return e}
  backup[path]=b;existed[path]=e==nil
  if e==nil {if e=os.WriteFile(path+".nimbus-backup-"+stamp,b,0600);e!=nil{return e}}
 }
 defer func(){if err==nil{return};for _,path:=range applied{var e error;if existed[path]{e=os.WriteFile(path,backup[path],0644)}else{e=os.Remove(path)};if e!=nil{err=fmt.Errorf("%v; cofnięcie %s: %v",err,path,e)}};if restartAttempted{if _,e:=mailRun("systemctl","restart","dovecot");e!=nil{err=fmt.Errorf("%v; restart po cofnięciu: %v",err,e)}}}()
 for path,b:=range changes{applied=append(applied,path);if err=os.WriteFile(path,b,0644);err!=nil{return err}}
 if _,err=mailRun("doveconf","-n");err!=nil{return err}
 data,e:=os.ReadFile("/etc/dovecot/users");if e!=nil&&!os.IsNotExist(e){return e}
 for _,account:=range readMailAccounts(){if err=prepareNimbusMailbox(account.Addr);err!=nil{return err}}
 if err=writeMailUsers(data);err!=nil{return err}
 restartAttempted=true
 if _,err=mailRun("systemctl","restart","dovecot");err!=nil{return err}
 return nil
}

func(s *Server)handleDovecotSetupPassdb(w http.ResponseWriter,r *http.Request){
 if r.Method!=http.MethodPost{jsonErr(w,"method not allowed",405);return}
 mailAccountMu.Lock();defer mailAccountMu.Unlock()
 if err:=setupNimbusMail();err!=nil{jsonErr(w,err.Error(),500);return}
 jsonOK(w,map[string]any{"status":"ok","fixed":[]string{"konfiguracja dopasowana do wersji Dovecot","wspólna ścieżka Maildir i uprawnienia","walidacja i restart zakończone"}})
}
