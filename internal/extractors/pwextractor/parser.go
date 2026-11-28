package pwextractor

import (
	"fmt"
	"github.com/egor3f/rssalchemy/internal/models"
	"github.com/egor3f/rssalchemy/internal/validators"
	"github.com/ericchiang/css"
	"github.com/labstack/gommon/log"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"strings"
	"unicode/utf8"
)

const (
	maxTitleLen       = 1 << 10
	maxDescriptionLen = 16 << 10
	maxContentLen     = 64 << 10
)

type htmlParser struct {
	task       models.Task
	dateParser DateParser
	baseURL    *urlParts
	maxPosts   int
}

func (p *htmlParser) parse(htmlStr string) (*models.TaskResult, error) {
	doc, err := html.Parse(strings.NewReader(htmlStr))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}

	var result models.TaskResult
	result.Title = truncateText(textFromSelector(doc, "title"), maxTitleLen)

	icon, err := firstAttr(doc, "link[rel=apple-touch-icon]", "href")
	if err != nil {
		log.Warnf("page icon url: %v", err)
	} else if icon != "" {
		result.Icon = absURL(icon, p.baseURL)
	}

	postNodes, err := selectNodes(doc, p.task.SelectorPost)
	if err != nil {
		return nil, fmt.Errorf("post selector: %w", err)
	}
	if len(postNodes) == 0 {
		return nil, fmt.Errorf("no posts on page")
	}
	log.Debugf("Posts count=%d", len(postNodes))

	for _, post := range postNodes {
		if len(result.Items) >= p.maxPosts {
			log.Debugf("posts limit %d reached, skip the rest", p.maxPosts)
			break
		}
		item, err := p.extractPost(post)
		if err != nil {
			log.Errorf("extract post fields: %v", err)
			continue
		}
		if len(item.Title) == 0 || len(item.Link) == 0 || item.Created.IsZero() {
			log.Warnf("post has no required fields, skip")
			continue
		}
		result.Items = append(result.Items, item)
	}
	if len(result.Items) == 0 {
		return nil, fmt.Errorf("extract failed for all posts")
	}
	return &result, nil
}

func (p *htmlParser) extractPost(post *html.Node) (models.FeedItem, error) {
	var item models.FeedItem

	item.Title = truncateText(textFromSelector(post, p.task.SelectorTitle), maxTitleLen)
	log.Debugf("---- POST: %s ----", item.Title)

	item.Link = absURL(attrFromSelector(post, p.task.SelectorLink, "href"), p.baseURL)

	if len(p.task.SelectorDescription) > 0 {
		item.Description = truncateText(textFromSelector(post, p.task.SelectorDescription), maxDescriptionLen)
	}

	if len(p.task.SelectorAuthor) > 0 {
		item.AuthorName = truncateText(textFromSelector(post, p.task.SelectorAuthor), maxTitleLen)
		item.AuthorLink = absURL(attrFromSelector(post, p.task.SelectorAuthor, "href"), p.baseURL)
	}

	if len(p.task.SelectorContent) > 0 {
		item.Content = truncateHTML(extractContentFromSelector(post, p.task.SelectorContent, p.baseURL), maxContentLen)
	}

	if len(p.task.SelectorEnclosure) > 0 {
		item.Enclosure = attrFromSelector(post, p.task.SelectorEnclosure, "src")
	}

	createdDateStr := ""
	switch p.task.CreatedExtractFrom {
	case models.ExtractFrom_InnerText:
		createdDateStr = textFromSelector(post, p.task.SelectorCreated)
	case models.ExtractFrom_Attribute:
		createdDateStr = attrFromSelector(post, p.task.SelectorCreated, p.task.CreatedAttributeName)
	default:
		return models.FeedItem{}, fmt.Errorf("invalid task.CreatedExtractFrom")
	}
	log.Debugf("date=%s", createdDateStr)
	createdDate, err := p.dateParser.ParseDate(createdDateStr)
	if err != nil {
		log.Errorf("dateparser: %v", err)
	} else {
		item.Created = createdDate
	}

	return item, nil
}

func selectNodes(root *html.Node, selector string) ([]*html.Node, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return nil, fmt.Errorf("selector is empty")
	}
	if validators.IsScopeSelector(selector) {
		return []*html.Node{root}, nil
	}
	if !validators.IsSupportedSelector(selector) {
		return nil, fmt.Errorf("unsupported selector: %s", selector)
	}
	sel, err := css.Parse(selector)
	if err != nil {
		return nil, err
	}
	return safeSelect(sel, root)
}

// safeSelect matches sel, turning a panic of the css fork (it panics on
// :has() and :scope while matching) into an error.
func safeSelect(sel *css.Selector, root *html.Node) (nodes []*html.Node, err error) {
	defer func() {
		if r := recover(); r != nil {
			nodes, err = nil, fmt.Errorf("select: %v", r)
		}
	}()
	return sel.Select(root), nil
}

func firstNode(root *html.Node, selector string) (*html.Node, error) {
	nodes, err := selectNodes(root, selector)
	if err != nil {
		return nil, err
	}
	if len(nodes) == 0 {
		return nil, nil
	}
	return nodes[0], nil
}

func textFromSelector(root *html.Node, selector string) string {
	node, err := firstNode(root, selector)
	if err != nil || node == nil {
		return ""
	}
	return nodeText(node)
}

func attrFromSelector(root *html.Node, selector string, attrName string) string {
	node, err := firstNode(root, selector)
	if err != nil || node == nil {
		return ""
	}
	return nodeAttr(node, attrName)
}

func firstAttr(root *html.Node, selector string, attrName string) (string, error) {
	node, err := firstNode(root, selector)
	if err != nil {
		return "", err
	}
	if node == nil {
		return "", nil
	}
	return nodeAttr(node, attrName), nil
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
			b.WriteString(" ")
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(n)
	return strings.TrimSpace(b.String())
}

func nodeAttr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

// truncateText cuts s to at most maxBytes bytes without splitting a UTF-8 sequence.
func truncateText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// truncateHTML cuts generated content to at most maxBytes bytes. A trailing partially
// cut tag or entity is dropped and tags left open by the cut are closed.
func truncateHTML(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	limit := maxBytes
	for limit > 0 {
		out := closeTags(cutMarkup(truncateText(s, limit)))
		if len(out) <= maxBytes {
			return out
		}
		limit -= len(out) - maxBytes
	}
	return ""
}

// cutMarkup drops a trailing partial tag ("<b") or entity ("&am").
func cutMarkup(s string) string {
	if lt := strings.LastIndexByte(s, '<'); lt > strings.LastIndexByte(s, '>') {
		s = s[:lt]
	}
	if amp := strings.LastIndexByte(s, '&'); amp > strings.LastIndexByte(s, ';') {
		s = s[:amp]
	}
	return s
}

// closeTags re-renders an html fragment, which closes unclosed elements.
func closeTags(s string) string {
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(s), body)
	if err != nil {
		return s
	}
	var b strings.Builder
	for _, n := range nodes {
		if err := html.Render(&b, n); err != nil {
			return s
		}
	}
	return b.String()
}
