package lixeiras

// AllowImages só existe nos testes (arquivo _test): deixa a listagem aceitar a imagem de disco que o PRÓPRIO teste criou. Não há
// flag, variável de ambiente nem campo exportado para isso no código de produção.
func AllowImages(d Deps) Deps { d.allowImages = true; return d }
