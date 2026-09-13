package api

import (
 "encoding/base64"
 "encoding/json"
 "fmt"
 "net/http"
 "os"
 "regexp"
 "strconv"
 "strings"
 "unicode/utf16"
)

// Mailbox names use modified UTF-7 until UTF8=ACCEPT is explicitly enabled.
func imapMailbox(name string)string{
 var out strings.Builder;var run []rune
 flush:=func(){if len(run)==0{return};units:=utf16.Encode(run);b:=make([]byte,len(units)*2);for i,u:=range units{b[2*i]=byte(u>>8);b[2*i+1]=byte(u)};out.WriteString("&"+strings.ReplaceAll(base64.RawStdEncoding.EncodeToString(b),"/",",")+"-");run=nil}
 for _,r:=range name{if r>=32&&r<=126{flush();if r=='&'{out.WriteString("&-")}else{out.WriteRune(r)}}else{run=append(run,r)}};flush();return out.String()
}
func decodeMailbox(name string)(string,error){
 var out strings.Builder
 for len(name)>0{at:=strings.IndexByte(name,'&');if at<0{out.WriteString(name);break};out.WriteString(name[:at]);name=name[at+1:];end:=strings.IndexByte(name,'-');if end<0{return "",fmt.Errorf("Nieprawidłowa nazwa folderu IMAP")};if end==0{out.WriteByte('&')}else{b,e:=base64.RawStdEncoding.DecodeString(strings.ReplaceAll(name[:end],",","/"));if e!=nil||len(b)%2!=0{return "",fmt.Errorf("Nieprawidłowe kodowanie folderu")};units:=make([]uint16,len(b)/2);for i:=range units{units[i]=uint16(b[2*i])<<8|uint16(b[2*i+1])};out.WriteString(string(utf16.Decode(units)))};name=name[end+1:]};return out.String(),nil
}
func validMailbox(name string)bool{return strings.TrimSpace(name)!=""&&len(name)<=240&&!strings.ContainsAny(name,"\r\n\x00")}
func imapChecked(c *imapConn,format string,args ...interface{})([]string,error){
 lines,err:=c.cmd(format,args...);if err!=nil{return lines,fmt.Errorf("Przerwane połączenie IMAP — odśwież folder przed ponowieniem")}
 if !c.ok(lines){detail:="Brak potwierdzenia IMAP";if len(lines)>0{detail=lines[len(lines)-1]};return lines,fmt.Errorf("%s",detail)};return lines,nil
}
func imapValidity(lines []string)uint64{for _,l:=range lines{if i:=strings.Index(l,"[UIDVALIDITY ");i>=0{var n uint64;fmt.Sscanf(l[i:],"[UIDVALIDITY %d",&n);return n}};return 0}
type webmailFolder struct{Name string `json:"name"`;Delimiter string `json:"delimiter"`;Selectable bool `json:"selectable"`;Protected bool `json:"protected"`;Trash bool `json:"trash"`}
var imapListPattern=regexp.MustCompile(`(?i)^\* LIST \(([^)]*)\) (NIL|"(?:[^"\\]|\\.)*") (.+)$`)
func unquoteMailbox(s string)(string,error){
 if len(s)>1&&s[0]=='"'&&s[len(s)-1]=='"'{s=s[1:len(s)-1];var out strings.Builder;for i:=0;i<len(s);i++{if s[i]=='\\'{i++;if i==len(s){return "",fmt.Errorf("Nieprawidłowy LIST")}};out.WriteByte(s[i])};return out.String(),nil};return s,nil
}
func listWebmailFolders(c *imapConn)([]webmailFolder,error){
 lines,err:=imapChecked(c,"LIST \"\" \"*\"");if err!=nil{return nil,err};folders:=[]webmailFolder{}
 for i,line:=range lines{m:=imapListPattern.FindStringSubmatch(line);if m==nil{continue};raw:=m[3]
  if strings.HasPrefix(raw,"{"){var n int;if _,e:=fmt.Sscanf(raw,"{%d}",&n);e!=nil||i+1>=len(lines)||len(lines[i+1])!=n{return nil,fmt.Errorf("Nieobsługiwana odpowiedź LIST")};raw=lines[i+1]}else{raw,err=unquoteMailbox(raw);if err!=nil{return nil,err}}
  name,e:=decodeMailbox(raw);if e!=nil{return nil,e};flags:=strings.ToLower(m[1]);protected:=false;trash:=strings.Contains(flags,"\\trash")||strings.EqualFold(name,"Trash")
  for _,standard:=range []string{"INBOX","Sent","Drafts","Junk","Trash"}{if strings.EqualFold(name,standard){protected=true}}
  for _,flag:=range []string{"\\sent","\\drafts","\\junk","\\trash","\\archive"}{if strings.Contains(flags,flag){protected=true}}
  delim,_:=unquoteMailbox(m[2]);if delim=="NIL"{delim=""};folders=append(folders,webmailFolder{name,delim,!strings.Contains(flags,"\\noselect"),protected,trash})
 }
 return folders,nil
}
func(s *Server)handleWebmailFolders(w http.ResponseWriter,r *http.Request){
 if r.Method!="GET"&&r.Method!="POST"&&r.Method!="DELETE"{jsonErr(w,"method not allowed",405);return}
 email,password:=getIMAPCreds(r);if email==""||password==""{jsonErr(w,"Brak logowania do skrzynki",401);return}
 c,err:=connectIMAP(email,password);if err!=nil{jsonErr(w,err.Error(),503);return};defer c.close()
 folders,err:=listWebmailFolders(c);if err!=nil{jsonErr(w,err.Error(),502);return}
 if r.Method=="GET"{jsonOK(w,map[string]any{"folders":folders});return}
 var req struct{Name string `json:"name"`;NewName string `json:"new_name"`;Action string `json:"action"`}
 if json.NewDecoder(http.MaxBytesReader(w,r.Body,8192)).Decode(&req)!=nil||!validMailbox(req.Name){jsonErr(w,"Nieprawidłowa nazwa folderu",400);return}
 var current *webmailFolder
 for i:=range folders{if folders[i].Name==req.Name{current=&folders[i];break}}
 if r.Method=="POST"&&req.Action=="create"{
  if current!=nil{jsonErr(w,"Folder już istnieje",409);return}
  _,err=imapChecked(c,"CREATE %s",imapQuote(imapMailbox(req.Name)))
 }else{
  if current==nil{jsonErr(w,"Folder nie istnieje",404);return}
  if current.Protected{jsonErr(w,"Nie można zmieniać ani usuwać folderu systemowego",409);return}
  for _,f:=range folders{if current.Delimiter!=""&&strings.HasPrefix(f.Name,current.Name+current.Delimiter){jsonErr(w,"Najpierw uporządkuj podfoldery",409);return}}
  if r.Method=="DELETE"{
   lines,e:=imapChecked(c,"EXAMINE %s",imapQuote(imapMailbox(req.Name)));if e!=nil{jsonErr(w,e.Error(),502);return}
   for _,l:=range lines{var n int;if _,e:=fmt.Sscanf(l,"* %d EXISTS",&n);e==nil&&n>0{jsonErr(w,"Folder zawiera wiadomości. Najpierw je przenieś lub usuń.",409);return}}
   _,err=imapChecked(c,"DELETE %s",imapQuote(imapMailbox(req.Name)))
  }else if req.Action=="rename"&&validMailbox(req.NewName){for _,f:=range folders{if strings.EqualFold(f.Name,req.NewName){jsonErr(w,"Folder docelowy już istnieje",409);return}};_,err=imapChecked(c,"RENAME %s %s",imapQuote(imapMailbox(req.Name)),imapQuote(imapMailbox(req.NewName)))
  }else{jsonErr(w,"Nieprawidłowa operacja",400);return}
 }
 if err!=nil{jsonErr(w,err.Error(),502);return};jsonOK(w,map[string]bool{"ok":true})
}

func(s *Server)handleWebmailPassword(w http.ResponseWriter,r *http.Request){
 if r.Method!="POST"{jsonErr(w,"method not allowed",405);return}
 email,password:=getIMAPCreds(r);email=strings.ToLower(strings.TrimSpace(email))
 var req struct{Password string `json:"password"`}
 if json.NewDecoder(http.MaxBytesReader(w,r.Body,8192)).Decode(&req)!=nil||len(req.Password)<6||len(req.Password)>1024||strings.ContainsAny(req.Password,"\r\n\x00"){jsonErr(w,"Hasło musi mieć 6–1024 znaków i nie może zawierać znaków końca linii",400);return}
 mailAccountMu.Lock();defer mailAccountMu.Unlock()
 c,err:=connectIMAP(email,password);if err!=nil{jsonErr(w,"Nie potwierdzono obecnego hasła skrzynki",401);return};c.close()
 data,err:=os.ReadFile("/etc/dovecot/users");if err!=nil{jsonErr(w,"Ta skrzynka nie obsługuje zmiany hasła w Nimbusie",409);return}
 lines:=strings.Split(string(data),"\n");found:=-1
 for i,l:=range lines{fields:=strings.Split(l,":");if len(fields)>=2&&strings.EqualFold(fields[0],email){found=i;break}}
 if found<0{jsonErr(w,"Ta skrzynka nie jest zarządzana przez Nimbus",409);return}
 hash,err:=hashDovecotPassword(req.Password);if err!=nil{jsonErr(w,err.Error(),500);return}
 fields:=strings.Split(lines[found],":");fields[1]=hash;lines[found]=strings.Join(fields,":")
 if err=writeMailUsers([]byte(strings.Join(lines,"\n")));err!=nil{jsonErr(w,err.Error(),500);return}
 mailRun("doveadm","auth","cache","flush",email)
 jsonOK(w,map[string]bool{"ok":true})
}

func(s *Server)webmailMessageAction(w http.ResponseWriter,r *http.Request,moving bool){
 if r.Method!="POST"{jsonErr(w,"method not allowed",405);return}
 var req struct{Folder string `json:"folder"`;Dest string `json:"dest"`;UID int `json:"uid"`;UIDs []int `json:"uids"`;Validity uint64 `json:"uidvalidity"`}
 if json.NewDecoder(http.MaxBytesReader(w,r.Body,16384)).Decode(&req)!=nil||!validMailbox(req.Folder)||req.Validity==0{jsonErr(w,"Odśwież folder przed wykonaniem operacji",400);return}
 if len(req.UIDs)==0&&req.UID>0{req.UIDs=[]int{req.UID}}
 if len(req.UIDs)==0||len(req.UIDs)>100{jsonErr(w,"Wybierz od 1 do 100 wiadomości",400);return}
 seen:=map[int]bool{};for _,uid:=range req.UIDs{if uid<1||uint64(uid)>4294967295||seen[uid]{jsonErr(w,"Nieprawidłowa lista wiadomości",400);return};seen[uid]=true}
 email,password:=getIMAPCreds(r);if email==""||password==""{jsonErr(w,"Brak logowania do skrzynki",401);return}
 c,err:=connectIMAP(email,password);if err!=nil{jsonErr(w,err.Error(),503);return};defer c.close()
 folders,err:=listWebmailFolders(c);if err!=nil{jsonErr(w,err.Error(),502);return}
 trash:="Trash";for _,f:=range folders{if f.Trash{trash=f.Name;break}}
 permanent:=!moving&&req.Folder==trash
 if !moving{req.Dest=trash}
 if !permanent&&(!validMailbox(req.Dest)||req.Dest==req.Folder){jsonErr(w,"Wybierz inny folder docelowy",400);return}
 caps,err:=imapChecked(c,"CAPABILITY");if err!=nil{jsonErr(w,err.Error(),502);return};supported:=" "+strings.Join(strings.Fields(strings.ToUpper(strings.Join(caps," ")))," ")+" "
 if permanent&&!strings.Contains(supported," UIDPLUS ")||!permanent&&!strings.Contains(supported," MOVE "){jsonErr(w,"Serwer IMAP nie obsługuje wymaganej operacji UIDPLUS/MOVE",409);return}
 lines,err:=imapChecked(c,"SELECT %s",imapQuote(imapMailbox(req.Folder)));if err!=nil{jsonErr(w,err.Error(),502);return}
 if imapValidity(lines)!=req.Validity{jsonErr(w,"Folder zmienił się na serwerze. Odśwież listę i zaznacz wiadomości ponownie.",409);return}
 if !permanent{
  exists:=false;for _,f:=range folders{if f.Name==req.Dest{exists=true}}
  if !exists{if req.Dest!="Trash"&&req.Dest!="Junk"{jsonErr(w,"Folder docelowy nie istnieje",404);return};if _,err=imapChecked(c,"CREATE %s",imapQuote(imapMailbox(req.Dest)));err!=nil{jsonErr(w,err.Error(),502);return}}
 }
 results:=[]map[string]any{}
 for _,uid:=range req.UIDs{
  e:=error(nil)
  search,se:=imapChecked(c,"UID SEARCH UID %d",uid);exists:=false
  if se==nil{for _,l:=range search{if strings.HasPrefix(l,"* SEARCH "){for _,n:=range strings.Fields(strings.TrimPrefix(l,"* SEARCH ")){if n==strconv.Itoa(uid){exists=true}}}}}
  if se!=nil{e=se}else if !exists{e=fmt.Errorf("Wiadomość już nie istnieje w tym folderze")}else if permanent{
   if _,e=imapChecked(c,"UID STORE %d +FLAGS.SILENT (\\Deleted)",uid);e==nil{_,e=imapChecked(c,"UID EXPUNGE %d",uid)}
  }else{_,e=imapChecked(c,"UID MOVE %d %s",uid,imapQuote(imapMailbox(req.Dest)))}
  item:=map[string]any{"uid":uid,"ok":e==nil};if e!=nil{item["error"]=e.Error()};results=append(results,item)
  if se!=nil{break}
 }
 jsonOK(w,map[string]any{"results":results,"permanent":permanent})
}
func(s *Server)handleWebmailDelete(w http.ResponseWriter,r *http.Request){s.webmailMessageAction(w,r,false)}
func(s *Server)handleWebmailMove(w http.ResponseWriter,r *http.Request){s.webmailMessageAction(w,r,true)}
