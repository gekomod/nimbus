package api
import("net/http/httptest";"strings";"testing";"os";"path/filepath";"encoding/json")
func TestFolderCreationRejectsConflict(t *testing.T){
 root:=t.TempDir();path:=filepath.Join(root,"Folder");body,_:=json.Marshal(map[string]string{"path":path})
 s:=&Server{}
 for _,want:=range []int{200,409}{
  w:=httptest.NewRecorder();s.handleFilesMkdir(w,httptest.NewRequest("POST","/",strings.NewReader(string(body))))
  if w.Code!=want{t.Fatalf("got %d want %d: %s",w.Code,want,w.Body.String())}
 }
}
func TestDeleteValidatesBatchBeforeMutation(t *testing.T){
 root:=t.TempDir();path:=filepath.Join(root,"keep");if err:=os.WriteFile(path,[]byte("keep"),0600);err!=nil{t.Fatal(err)}
 body,_:=json.Marshal(map[string]any{"paths":[]string{path,"/"}})
 w:=httptest.NewRecorder();(&Server{}).handleFilesDelete(w,httptest.NewRequest("POST","/",strings.NewReader(string(body))))
 if w.Code!=400{t.Fatal(w.Code)};if _,err:=os.Stat(path);err!=nil{t.Fatal("partial deletion before validation")}
}
