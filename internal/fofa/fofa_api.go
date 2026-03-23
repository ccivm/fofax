package fofa

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/xiecat/fofax/internal/cli"
	"github.com/xiecat/fofax/internal/printer"
	"github.com/xiecat/fofax/internal/utils"
)

type FoFa struct {
	page    int64
	next    string // 用于存储 next API 返回的 next 值
	FetchFn fieldFn
	option  *cli.Options
	client  *http.Client
}

type ApiResults struct {
	Mode    string     `json:"mode"`
	Error   bool       `json:"error"`
	ErrMsg  string     `json:"errmsg"`
	Query   string     `json:"query"`
	Page    int        `json:"page"`
	Size    int        `json:"size"`
	Next    string     `json:"next"` // next API 返回的 next 值，用于下一次请求
	Results [][]string `json:"results"`
}

type fieldFn func(fields []string, allSize int32) bool

//type fixUrlFn func(hostInfo *utils.FixUrl, allSize int32) bool

func NewFoFa(option *cli.Options) *FoFa {

	return &FoFa{
		option: option,
		client: option.Xclient,
	}
}

func (f *FoFa) SetFetchCallback(fn func(fields []string, allSize int32) bool) {
	f.FetchFn = fn
}

func (f *FoFa) buildQueryUrl(queryStr string) string {
	baseURL := f.option.FoFaURL
	//if f.option.Next {
	//	baseURL = "https://fofa.info"
	//}
	return baseURL + queryStr
}

func (f *FoFa) fetchByFields(fields string, queryStr string) bool {
	maxSize := f.option.FetchSize
	if maxSize < 0 {
		// max window限制
		maxSize = 10000 * 50000
	}

	fieldList := normalizeFieldList(fields)
	if f.option.AutoSplitTime && !f.option.Coin {
		if queryContainsTimeRange(queryStr) {
			printer.Infof("Auto split time is ignored because the query already contains before=/after=")
		} else {
			return f.fetchByTimeSplit(fieldList, queryStr, maxSize)
		}
	}
	return f.fetchByPage(fieldList, queryStr, maxSize)
}

func (f *FoFa) fetchByPage(fieldList []string, queryStr string, maxSize int) bool {
	f.page = 1
	f.next = ""

	for {
		perPage := int(math.Min(float64(maxSize), 10000))
		apiResult, err := f.request(queryStr, fieldList, perPage, f.page, f.next)
		if err != nil {
			printer.Errorf("%s", printer.HandlerLine(err.Error()))
			return false
		}

		f.logFetchStatus(queryStr, apiResult)
		if !f.consumeResults(apiResult.Results, int32(apiResult.Size)) {
			return true
		}

		if f.option.Next {
			f.next = apiResult.Next
		}

		if len(apiResult.Results) == 0 || maxSize < perPage {
			return true
		}

		if f.option.Next && f.next == "" {
			return true
		}

		maxSize -= perPage
		if maxSize <= 0 {
			return true
		}

		if !f.option.Coin {
			printer.Infof("Use fofa coins to get more than 10,000 data please use -coin to confirm")
			return true
		}

		if !f.option.Next {
			f.page++
		}
		printer.Infof("The fofa coin will be deducted !!!")
		time.Sleep(time.Duration(f.option.ReqIntervalTime) * time.Millisecond)
	}
}

func (f *FoFa) fetchByTimeSplit(fieldList []string, baseQuery string, remaining int) bool {
	if remaining <= 0 {
		return true
	}

	currentUpper := defaultSplitUpperBound(time.Now())
	currentQuery := buildBeforeQuery(baseQuery, formatSplitTime(currentUpper))
	currentCount, err := f.countQuery(currentQuery)
	if err != nil {
		printer.Errorf("%s", printer.HandlerLine(err.Error()))
		return false
	}
	if currentCount <= 0 {
		return true
	}

	countCache := map[string]int{
		formatSplitTime(currentUpper): currentCount,
	}
	printer.Infof("Auto split baseline before=\"%s\" total=%d", formatSplitTime(currentUpper), currentCount)

	for remaining > 0 && currentCount > 0 {
		perPage := int(math.Min(float64(remaining), 10000))
		apiResult, reqErr := f.request(currentQuery, fieldList, perPage, 1, "")
		if reqErr != nil {
			printer.Errorf("%s", printer.HandlerLine(reqErr.Error()))
			return false
		}

		f.logFetchStatus(currentQuery, apiResult)
		if !f.consumeResults(apiResult.Results, int32(currentCount)) {
			return true
		}

		fetched := len(apiResult.Results)
		remaining -= fetched
		if remaining <= 0 || fetched == 0 || currentCount <= fetched {
			return true
		}

		targetCount := currentCount - fetched
		nextUpper, nextCount, findErr := f.findSplitUpperBound(baseQuery, currentUpper, targetCount, countCache)
		if findErr != nil {
			printer.Errorf("%s", printer.HandlerLine(findErr.Error()))
			return false
		}
		if !nextUpper.Before(currentUpper) || nextCount >= currentCount {
			printer.Infof("Auto split stopped because the cursor could not move backward further")
			return true
		}

		currentUpper = nextUpper
		currentCount = nextCount
		currentQuery = buildBeforeQuery(baseQuery, formatSplitTime(currentUpper))
		printer.Infof("Auto split move cursor to before=\"%s\" remaining-total=%d", formatSplitTime(currentUpper), currentCount)
		time.Sleep(time.Duration(f.option.ReqIntervalTime) * time.Millisecond)
	}
	return true
}

func (f *FoFa) countQuery(queryStr string) (int, error) {
	apiResult, err := f.request(queryStr, []string{"host", "port"}, 1, 1, "")
	if err != nil {
		return 0, err
	}
	return apiResult.Size, nil
}

func (f *FoFa) findSplitUpperBound(baseQuery string, currentUpper time.Time, targetCount int, countCache map[string]int) (time.Time, int, error) {
	upperKey := formatSplitTime(currentUpper)
	upperCount := countCache[upperKey]
	if upperCount <= targetCount {
		return currentUpper, upperCount, nil
	}

	lowTime := currentUpper.Add(-24 * time.Hour)
	lowCount, err := f.countBeforeWithCache(baseQuery, lowTime, countCache)
	if err != nil {
		return time.Time{}, 0, err
	}

	step := 48 * time.Hour
	for lowCount > targetCount && lowTime.After(autoSplitMinTime) {
		nextLow := currentUpper.Add(-step)
		if nextLow.Before(autoSplitMinTime) {
			nextLow = autoSplitMinTime
		}
		lowTime = nextLow
		lowCount, err = f.countBeforeWithCache(baseQuery, lowTime, countCache)
		if err != nil {
			return time.Time{}, 0, err
		}
		if lowTime.Equal(autoSplitMinTime) {
			break
		}
		step *= 2
	}

	highTime := currentUpper
	highCount := upperCount
	if lowCount > targetCount {
		return lowTime, lowCount, nil
	}

	for highTime.Unix()-lowTime.Unix() > 1 {
		midUnix := (lowTime.Unix() + highTime.Unix()) / 2
		midTime := time.Unix(midUnix, 0).UTC()
		midCount, cacheErr := f.countBeforeWithCache(baseQuery, midTime, countCache)
		if cacheErr != nil {
			return time.Time{}, 0, cacheErr
		}
		if midCount <= targetCount {
			lowTime = midTime
			lowCount = midCount
		} else {
			highTime = midTime
			highCount = midCount
		}
	}

	if highCount <= targetCount && highTime.Before(currentUpper) {
		return highTime, highCount, nil
	}
	return lowTime, lowCount, nil
}

func (f *FoFa) countBeforeWithCache(baseQuery string, beforeTime time.Time, countCache map[string]int) (int, error) {
	key := formatSplitTime(beforeTime)
	if count, ok := countCache[key]; ok {
		return count, nil
	}

	queryStr := buildBeforeQuery(baseQuery, key)
	count, err := f.countQuery(queryStr)
	if err != nil {
		return 0, err
	}
	countCache[key] = count
	return count, nil
}

func (f *FoFa) request(queryStr string, fieldList []string, perPage int, page int64, next string) (*ApiResults, error) {
	if f.option.Debug {
		printer.Debugf("FoFa Size : %d", perPage)
		printer.Debugf("FoFa input Query of: %s", queryStr)
	}

	var isOptionsArgs string
	if f.option.Include {
		isOptionsArgs = "&fraud=true"
	}
	if f.option.OldData {
		isOptionsArgs += "&full=true"
	}
	auth := fmt.Sprintf("key=%s", f.option.FoFaKey)

	if f.option.FoFaEmail != "" {
		auth = fmt.Sprintf("email=%s&key=%s", f.option.FoFaEmail, f.option.FoFaKey)
	}

	apiPath := "/api/v1/search/all"
	if f.option.Next {
		apiPath = "/api/v1/search/next"
	}

	fields := strings.Join(fieldList, ",")
	var uri string
	if f.option.Next && next != "" {
		uri = fmt.Sprintf(
			"%s?%s%s&qbase64=%s&size=%d&next=%s&fields=%s",
			apiPath, auth, isOptionsArgs,
			base64.StdEncoding.EncodeToString([]byte(queryStr)),
			perPage,
			next,
			fields,
		)
	} else {
		uri = fmt.Sprintf(
			"%s?%s%s&qbase64=%s&size=%d&page=%d&fields=%s",
			apiPath, auth, isOptionsArgs,
			base64.StdEncoding.EncodeToString([]byte(queryStr)),
			perPage,
			page,
			fields,
		)
	}

	fullURL := f.buildQueryUrl(uri)
	if f.option.Debug {
		printer.Debug(utils.HiddenUrlKey(f.option.ShowPrivacy, fullURL))
	}
	req, err := http.NewRequest("GET", fullURL, nil)
	if err != nil {
		return nil, errors.New("request failed: " + utils.HiddenUrlKey(f.option.ShowPrivacy, err.Error()))
	}
	if f.option.FetchFields != cli.DefaultField {
		printer.Debugf("Fields : %s", strings.Join(strings.Split(f.option.FetchFields, ","), f.option.FetchFieldsSplit))
	}

	req.Header.Set("fofax-client-%s", cli.FoFaXVersion)
	start := time.Now().UnixMilli()
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, errors.New("request failed: " + utils.HiddenUrlKey(f.option.ShowPrivacy, err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Http Status Code : %d", resp.StatusCode)
	}

	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return nil, errors.New("body read failed: " + err.Error())
	}
	if f.option.Debug {
		printer.Debugf("Resp Time: %.2f/millis", float64(time.Now().UnixMilli()-start))
	}

	var apiResult ApiResults
	if err := json.Unmarshal(body, &apiResult); err != nil {
		return nil, fmt.Errorf("Json Unmarshal Failed: %s", string(body))
	}
	if len(apiResult.ErrMsg) != 0 && apiResult.Error {
		return nil, fmt.Errorf("FoFa Response ErrMsg: %s", apiResult.ErrMsg)
	}
	return &apiResult, nil
}

func (f *FoFa) consumeResults(results [][]string, total int32) bool {
	for _, result := range results {
		if !f.FetchFn(result, total) {
			return false
		}
	}
	return true
}

func (f *FoFa) logFetchStatus(queryStr string, apiResult *ApiResults) {
	if f.option.Debug {
		printer.Debugf("Fofa Api Query: %s", apiResult.Query)
	}
	if f.option.FetchFFIWithQueryAndSize {
		printer.Successf("Fetch Data From [%s]: [%d/%d]", queryStr, len(apiResult.Results), apiResult.Size)
		return
	}
	printer.Successf("Fetch Data From FoFa: [%d/%d]", len(apiResult.Results), apiResult.Size)
}

// FetchFullHostInfo 提取完整带协议的字段
func (f *FoFa) FetchFullHostInfo(queryStr string) bool {
	return f.fetchByFields("protocol,ip,port,host,city", queryStr)
}

// FetchOneField 提取指定的字段
func (f *FoFa) FetchOneField(field, queryStr string) bool {
	return f.fetchByFields(field, queryStr)
}

// FetchField 提取指定的字段
func (f *FoFa) FetchField(field, queryStr string) bool {
	return f.fetchByFields(field, queryStr)
}

// FetchTitlesOfDomain 提取 title
func (f *FoFa) FetchTitlesOfDomain(queryStr string) bool {
	return f.fetchByFields("protocol,ip,port,host,city,title,country", queryStr)
}

// FetchJarmOfDomain 提取 title
func (f *FoFa) FetchJarmOfDomain(queryStr string) bool {
	return f.fetchByFields("protocol,ip,port,host,city,jarm,country", queryStr)
}

func (f *FoFa) Fetch(queryStr string) bool {
	return f.fetchByFields("host,port,ip,country", queryStr)
}
