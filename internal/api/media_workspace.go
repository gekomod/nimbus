package api

import (
 "context"
 "encoding/json"
 "fmt"
 "net/http"
 "os"
 "os/exec"
 "path/filepath"
 "strings"
 "sync"
 "time"
)

func mediaServerKind(s MediaServer) string { if s.Type!="" { return strings.ToLower(s.Type) }; for _,kind:=range []string{"jellyfin","plex","emby","navidrome"} {if strings.Contains(strings.ToLower(s.ID+" "+s.Name),kind){return kind}}; return s.ID }

func mediaDocker(args ...string)([]byte,error){ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second);defer cancel();out,err:=exec.CommandContext(ctx,"docker",args...).CombinedOutput();if err!=nil{return out,fmt.Errorf("Docker: %s (%v)",strings.TrimSpace(string(out)),err)};return out,nil}
type mediaContainer struct{ID string `json:"Id"`;Name string;Config struct{Image string};State struct{Running bool};HostConfig struct{NetworkMode string;RestartPolicy struct{Name string}};NetworkSettings struct{Ports map[string][]struct{HostIP string;HostPort string}};Mounts []struct{Source string;Destination string;Type string}}
func inspectMediaContainer(id string)(*mediaContainer,error){if id==""||strings.HasPrefix(id,"-"){return nil,fmt.Errorf("Nieprawidłowy kontener")};out,err:=mediaDocker("inspect",id);if err!=nil{return nil,err};var all []mediaContainer;if json.Unmarshal(out,&all)!=nil||len(all)!=1{return nil,fmt.Errorf("Nieprawidłowa odpowiedź Docker inspect")};return &all[0],nil}
func mediaImageKind(image string)string{image=strings.ToLower(strings.Split(image,"@")[0]);image=strings.Split(image,":")[0];switch image{case "jellyfin/jellyfin","linuxserver/jellyfin","lscr.io/linuxserver/jellyfin":return "jellyfin";case "plexinc/pms-docker","linuxserver/plex","lscr.io/linuxserver/plex":return "plex";case "emby/embyserver","linuxserver/emby","lscr.io/linuxserver/emby":return "emby";case "deluan/navidrome":return "navidrome"};return ""}
func(s *Server)handleMediaDiscover(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{jsonErr(w,"method not allowed",405);return};out,err:=mediaDocker("ps","-a","--format","{{json .}}");if err!=nil{jsonErr(w,err.Error(),503);return};found:=[]map[string]any{};for _,line:=range strings.Split(string(out),"\n"){var row struct{ID string;Image string};if json.Unmarshal([]byte(line),&row)!=nil{continue};kind:=mediaImageKind(row.Image);if kind==""{continue};c,err:=inspectMediaContainer(row.ID);if err!=nil{continue};port:=map[string]string{"jellyfin":"8096","emby":"8096","plex":"32400","navidrome":"4533"}[kind];address:="";bindings:=c.NetworkSettings.Ports[port+"/tcp"];if len(bindings)>0{host:=bindings[0].HostIP;if host==""||host=="0.0.0.0"||host=="::"{host="127.0.0.1"};if strings.Contains(host,":"){host="["+host+"]"};address="http://"+host+":"+bindings[0].HostPort}else if c.HostConfig.NetworkMode=="host"{address="http://localhost:"+port};found=append(found,map[string]any{"container_id":c.ID,"id":"docker_"+row.ID,"name":kind+" · "+strings.TrimPrefix(c.Name,"/"),"type":kind,"url":address,"image":c.Config.Image,"active":c.State.Running,"mounts":c.Mounts})};jsonOK(w,map[string]any{"containers":found})}

type mediaEvent struct{At string `json:"at"`;Server string `json:"server"`;Action string `json:"action"`;Status int `json:"status"`}
var mediaHistoryMu sync.Mutex
const mediaHistoryPath="/etc/nimbus/media-history.json"
func mediaEvents()[]mediaEvent{var list []mediaEvent;if b,err:=os.ReadFile(mediaHistoryPath);err==nil{json.Unmarshal(b,&list)};if list==nil{list=[]mediaEvent{}};return list}
func appendMediaEvent(e mediaEvent){mediaHistoryMu.Lock();defer mediaHistoryMu.Unlock();list:=append([]mediaEvent{e},mediaEvents()...);if len(list)>200{list=list[:200]};b,err:=json.Marshal(list);if err!=nil{return};if os.MkdirAll(filepath.Dir(mediaHistoryPath),0755)!=nil{return};f,err:=os.CreateTemp(filepath.Dir(mediaHistoryPath),".media-history-*");if err!=nil{return};name:=f.Name();defer os.Remove(name);if _,err=f.Write(b);err!=nil{f.Close();return};if f.Close()!=nil{return};os.Rename(name,mediaHistoryPath)}
type mediaResponse struct{http.ResponseWriter;status int}
func(w *mediaResponse)WriteHeader(n int){w.status=n;w.ResponseWriter.WriteHeader(n)}
func withMediaHistory(next http.HandlerFunc)http.HandlerFunc{return func(w http.ResponseWriter,r *http.Request){capture:=&mediaResponse{ResponseWriter:w,status:200};next(capture,r);if r.Method=="GET"||r.Method=="HEAD"{return};path:=strings.TrimPrefix(r.URL.Path,"/api/media/");if strings.HasPrefix(path,"proxy/"){path=strings.TrimPrefix(path,"proxy/")+"/"+r.URL.Query().Get("action")};parts:=strings.SplitN(path,"/",2);action:=r.Method;if len(parts)>1{action+=" "+parts[1]};appendMediaEvent(mediaEvent{time.Now().UTC().Format(time.RFC3339),parts[0],action,capture.status})}}
func(s *Server)handleMediaHistory(w http.ResponseWriter,r *http.Request){if r.Method!="GET"{jsonErr(w,"method not allowed",405);return};mediaHistoryMu.Lock();list:=mediaEvents();mediaHistoryMu.Unlock();filtered:=[]mediaEvent{};for _,e:=range list{if r.URL.Query().Get("server")==""||e.Server==r.URL.Query().Get("server"){filtered=append(filtered,e)}};jsonOK(w,map[string]any{"events":filtered})}
